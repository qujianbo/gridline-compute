// Package kube reconciles pre-reserved attempts with Kubernetes batch Jobs.
package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gridline/platform/internal/ledger"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

type Runner struct {
	nodeSelector map[string]string
	batch        batchclient.BatchV1Interface
	core         coreclient.CoreV1Interface
	image        string
}

func New(configPath, image string) (*Runner, error) {
	if strings.TrimSpace(image) == "" {
		return nil, errors.New("set -workload-image to the CPU workload image")
	}
	var cfg *rest.Config
	var err error
	if configPath == "" {
		cfg, err = rest.InClusterConfig()
	} else {
		cfg, err = clientcmd.BuildConfigFromFlags("", configPath)
	}
	if err != nil {
		return nil, err
	}
	cfg.Timeout = 6 * time.Second
	b, err := batchclient.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	c, err := coreclient.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Runner{batch: b, core: c, image: image}, nil
}
func manifest(j ledger.ClusterJob, image string) *batch.Job {
	labels := map[string]string{"task_id": j.Task, "tenant_id": j.Tenant, "attempt": strconv.Itoa(j.Number)}
	args := []string{"--size", strconv.FormatInt(j.Params.N, 10), "--slots", strconv.Itoa(j.Slots), "--seconds", strconv.Itoa(j.Params.Seconds), "--attempt", strconv.Itoa(j.Number)}
	if j.Params.FailFirst {
		args = append(args, "--fail-first")
	}
	resources := core.ResourceList{core.ResourceCPU: *resource.NewMilliQuantity(int64(j.CPU), resource.DecimalSI), core.ResourceMemory: resource.MustParse(strconv.Itoa(j.Memory) + "Mi")}
	zero := int32(0)
	off := false
	container := core.Container{
		Name: "dot", Image: image, Args: args,
		Resources: core.ResourceRequirements{Requests: resources, Limits: resources.DeepCopy()},
	}
	return &batch.Job{
		ObjectMeta: meta.ObjectMeta{
			Name: j.Name, Namespace: j.Namespace, Labels: labels,
			Annotations: map[string]string{"gridline.io/simulated-gpu-slots": strconv.Itoa(j.Slots)},
		},
		Spec: batch.JobSpec{
			BackoffLimit: &zero,
			Template: core.PodTemplateSpec{
				ObjectMeta: meta.ObjectMeta{Labels: labels},
				Spec:       core.PodSpec{AutomountServiceAccountToken: &off, RestartPolicy: core.RestartPolicyNever, Containers: []core.Container{container}},
			},
		},
	}
}
func (r *Runner) Run(ctx context.Context, s *ledger.Store, wake <-chan struct{}) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := r.step(ctx, s); err != nil && ctx.Err() == nil {
			slog.Error("cluster scan", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
	}
}
func (r *Runner) step(ctx context.Context, s *ledger.Store) error {
	if err := s.AdmitFor(ctx, time.Now(), "kubernetes"); err != nil {
		return err
	}
	jobs, err := s.ClusterActive(ctx)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := r.reconcile(ctx, s, j); err != nil {
			slog.Warn("cluster observation deferred", "task_id", j.Task, "attempt", j.Number, "error", err)
		}
	}
	return nil
}
func (r *Runner) reconcile(ctx context.Context, s *ledger.Store, j ledger.ClusterJob) error {
	jobs := r.batch.Jobs(j.Namespace)
	job, err := jobs.Get(ctx, j.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		if j.UID != "" {
			return r.missing(ctx, s, j)
		}
		spec := manifest(j, r.image)
		spec.Spec.Template.Spec.NodeSelector = r.nodeSelector
		job, err = jobs.Create(ctx, spec, meta.CreateOptions{})
		if apierrors.IsInvalid(err) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			return s.Observe(ctx, j, ledger.Observation{State: "Failed", Collection: "skipped", Reason: "创建 Job 被拒绝：" + err.Error()}, time.Now())
		}
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if j.UID != "" && string(job.UID) != j.UID {
		return r.missing(ctx, s, j)
	}
	if job.UID == "" || job.Labels["task_id"] != j.Task || job.Labels["tenant_id"] != j.Tenant || job.Labels["attempt"] != strconv.Itoa(j.Number) {
		return fmt.Errorf("job identity conflict in %s/%s", j.Namespace, j.Name)
	}
	if j.UID == "" {
		j.UID = string(job.UID)
		if err = s.RememberJob(ctx, j.ID, j.UID); err != nil {
			return err
		}
	}
	pods, err := r.ownedPods(ctx, j)
	if err != nil {
		return err
	}
	o := ledger.Observation{State: "Pending", UID: j.UID, Reason: "等待 Job 创建 Pod"}
	if len(pods) > 0 {
		p := pods[0]
		o.Pod = p.Name
		o.Node = p.Spec.NodeName
		o.Reason = p.Status.Message
		for _, c := range p.Status.Conditions {
			if c.Type == core.PodScheduled && c.Status == core.ConditionFalse {
				o.Reason = c.Reason + ": " + c.Message
			}
		}
		if p.Status.Phase == core.PodRunning {
			o.State = "Running"
		}
		for _, c := range p.Status.ContainerStatuses {
			if c.Name != "dot" {
				continue
			}
			if w := c.State.Waiting; w != nil {
				o.Reason = w.Reason + ": " + w.Message
			}
			if running := c.State.Running; running != nil && !running.StartedAt.IsZero() {
				o.StartTime = &running.StartedAt.Time
			}
			if term := c.State.Terminated; term != nil {
				if !term.StartedAt.IsZero() {
					o.StartTime = &term.StartedAt.Time
				}
				o.Exit = &term.ExitCode
			}
		}
		if p.Status.Phase != core.PodPending {
			lines, limit := int64(200), int64(65536)
			raw, e := r.core.Pods(j.Namespace).GetLogs(p.Name, &core.PodLogOptions{Container: "dot", TailLines: &lines, LimitBytes: &limit}).DoRaw(ctx)
			if e != nil {
				o.LogError = e.Error()
			} else {
				text := string(raw)
				o.Logs = &text
			}
		}
		if p.Status.Phase == core.PodPending && o.Reason == "" {
			events, e := r.core.Events(j.Namespace).List(ctx, meta.ListOptions{FieldSelector: "involvedObject.uid=" + string(p.UID)})
			if e == nil && len(events.Items) > 0 {
				last := events.Items[len(events.Items)-1]
				o.Reason = last.Reason + ": " + last.Message
			}
		}
	}
	for _, c := range job.Status.Conditions {
		if c.Status != core.ConditionTrue {
			continue
		}
		switch c.Type {
		case batch.JobFailed:
			o.State = "Failed"
			o.Collection = "skipped"
			o.Reason = strings.TrimSpace(c.Reason + " " + c.Message)
		case batch.JobComplete:
			o.State = "Succeeded"
			o.Reason = ""
			o.Result, o.Collection, o.ResultError = parseResult(o.Logs, o.LogError)
		}
	}
	return s.Observe(ctx, j, o, time.Now())
}
func parseResult(logs *string, readErr string) (json.RawMessage, string, string) {
	if readErr != "" {
		return nil, "error", readErr
	}
	if logs != nil {
		lines := strings.Split(*logs, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			var result struct {
				Result *int64 `json:"result"`
			}
			if json.Unmarshal([]byte(lines[i]), &result) == nil && result.Result != nil {
				return json.RawMessage(lines[i]), "collected", ""
			}
		}
	}
	return nil, "missing", "未找到点积结果 JSON"
}
func (r *Runner) ownedPods(ctx context.Context, j ledger.ClusterJob) ([]core.Pod, error) {
	list, err := r.core.Pods(j.Namespace).List(ctx, meta.ListOptions{LabelSelector: "batch.kubernetes.io/controller-uid=" + j.UID})
	if err != nil {
		return nil, err
	}
	var pods []core.Pod
	for _, p := range list.Items {
		owner := meta.GetControllerOf(&p)
		if owner != nil && string(owner.UID) == j.UID && owner.Kind == "Job" {
			pods = append(pods, p)
		}
	}
	return pods, nil
}
func (r *Runner) missing(ctx context.Context, s *ledger.Store, j ledger.ClusterJob) error {
	pods, err := r.ownedPods(ctx, j)
	if err != nil {
		return err
	}
	for _, p := range pods {
		if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
			return nil
		}
	}
	return s.Observe(ctx, j, ledger.Observation{UID: j.UID, State: "Failed", Collection: "skipped", Reason: "JobMissing"}, time.Now())
}

type Node struct {
	Name   string `json:"name"`
	Ready  bool   `json:"ready"`
	CPU    int64  `json:"cpu_m"`
	Memory int64  `json:"memory_mib"`
}

func (r *Runner) Nodes(ctx context.Context) ([]Node, error) {
	list, err := r.core.Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := []Node{}
	for _, n := range list.Items {
		x := Node{Name: n.Name, CPU: n.Status.Allocatable.Cpu().MilliValue(), Memory: n.Status.Allocatable.Memory().Value() / (1024 * 1024)}
		for _, c := range n.Status.Conditions {
			if c.Type == core.NodeReady {
				x.Ready = c.Status == core.ConditionTrue
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (r *Runner) SetNodeSelector(selector string) error {
	if selector == "" {
		return nil
	}
	k, v, ok := strings.Cut(selector, "=")
	if !ok || len(validation.IsQualifiedName(k)) > 0 || len(validation.IsValidLabelValue(v)) > 0 {
		return errors.New("expected a Kubernetes label key=value")
	}
	r.nodeSelector = map[string]string{k: v}
	return nil
}
