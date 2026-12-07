package kube

import (
	"context"
	"encoding/json"
	"gridline/platform/internal/ledger"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Exercise the client-go transport and real SQLite transactions without a cluster.
func TestReconciliation(t *testing.T) {
	for _, end := range []string{"complete", "missing", "missing-result"} {
		t.Run(end, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "state.db")
			open := func() *ledger.Store {
				s, e := ledger.Open(ctx, path)
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { s.DB.Close() })
				return s
			}
			s := open()
			ok := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ok(s.Bootstrap(ctx, strings.Repeat("a", 32), strings.Repeat("b", 32), 1))
			_, err := s.Set(ctx, "admin", "alpha", 1, 1)
			ok(err)
			id, err := s.Submit(ctx, "alpha", "member", "key", ledger.Submission{Name: "dot", Slots: 1, CPU: 500, Memory: 256, Parameters: ledger.Parameters{N: 27}})
			ok(err)
			ok(s.AdmitFor(ctx, time.Now(), "kubernetes"))
			active, err := s.ClusterActive(ctx)
			ok(err)
			j := active[0]
			job := manifest(j, "test/dot:1")
			spec := job.Spec.Template.Spec
			c := spec.Containers[0]
			if job.Namespace != "gridline-alpha" || spec.RestartPolicy != core.RestartPolicyNever || *spec.AutomountServiceAccountToken || *job.Spec.BackoffLimit != 0 || len(c.Resources.Requests) != 2 || c.Resources.Limits.Cpu().MilliValue() != 500 || c.Resources.Requests.Memory().Value() != 256*1024*1024 || spec.Containers[0].Image != "test/dot:1" || job.Spec.Template.Labels["task_id"] != id {
				t.Fatal("invalid Job manifest")
			}
			job.UID = "uid-1"
			owner := true
			pod := core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod-1", UID: "pod-uid", OwnerReferences: []meta.OwnerReference{{UID: job.UID, Kind: "Job", Controller: &owner}}}}
			var mu sync.Mutex
			phase := "lost"
			creates := 0
			set := func(p string) { mu.Lock(); phase = p; mu.Unlock() }
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				send := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
				status := func(code int, reason string) {
					send(code, meta.Status{TypeMeta: meta.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: int32(code), Reason: meta.StatusReason(reason)})
				}
				switch {
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/jobs"):
					creates++
					status(504, "Timeout") // server stored it before response failed
				case strings.HasSuffix(r.URL.Path, "/"+job.Name):
					if phase == "offline" {
						status(503, "ServiceUnavailable")
						return
					}
					if creates == 0 || strings.HasPrefix(phase, "deleted") {
						status(404, "NotFound")
						return
					}
					obj := job.DeepCopy()
					if phase == "complete" {
						obj.Status.Conditions = []batch.JobCondition{{Type: batch.JobComplete, Status: core.ConditionTrue}}
					}
					send(200, obj)
				case strings.HasSuffix(r.URL.Path, "/pods"):
					p := pod.DeepCopy()
					p.Spec.NodeName = "cpu-1"
					p.Status.Phase = core.PodRunning
					if phase == "pending" {
						p.Spec.NodeName = ""
						p.Status.Phase = core.PodPending
						p.Status.Conditions = []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "Insufficient cpu"}}
					}
					list := core.PodList{Items: []core.Pod{*p}}
					if phase == "deleted-done" {
						list.Items = nil
					}
					send(200, list)
				case strings.HasSuffix(r.URL.Path, "/log"):
					if r.URL.Query().Get("tailLines") != "200" {
						t.Error("log request missing limit")
					}
					if end == "missing-result" {
						w.Write([]byte("no JSON"))
					} else {
						w.Write([]byte("started\n{\"result\":27}\n"))
					}
				default:
					t.Errorf("unexpected %s", r.URL.Path)
					status(404, "NotFound")
				}
			}))
			defer api.Close()
			cfg := &rest.Config{Host: api.URL}
			b, err := batchclient.NewForConfig(cfg)
			ok(err)
			k, err := coreclient.NewForConfig(cfg)
			ok(err)
			runner := Runner{batch: b, core: k, image: "test/dot:1"}
			reconcile := func() error {
				jobs, e := s.ClusterActive(ctx)
				if e != nil {
					return e
				}
				if len(jobs) != 1 {
					t.Fatalf("expected 1 active: %v", jobs)
				}
				return runner.reconcile(ctx, s, jobs[0])
			}
			if reconcile() == nil {
				t.Fatal("lost response should be retried")
			}
			ok(s.DB.Close())
			s = open()
			set("pending")
			ok(reconcile())
			read := func() ledger.Execution { items, e := s.Executions(ctx, "alpha", id, 10, 0); ok(e); return items[0] }
			e := read()
			if e.State != "Pending" || e.Pod != "pod-1" || !strings.Contains(e.Reason, "Insufficient cpu") {
				t.Fatal(e)
			}
			set("running")
			ok(reconcile())
			if e = read(); e.State != "Running" || e.Node != "cpu-1" {
				t.Fatal(e)
			}
			set("offline")
			if reconcile() == nil {
				t.Fatal("expected outage")
			}
			v, err := s.Snapshot(ctx)
			ok(err)
			if v.Tenants[0].Used != 1 || read().State != "Running" {
				t.Fatal(v)
			}
			_, err = s.Set(ctx, "admin", "alpha", v.Version, 0)
			ok(err)
			if end == "missing" {
				set("deleted-live")
				ok(reconcile())
				if read().State != "Running" {
					t.Fatal("released while pod was active")
				}
				set("deleted-done")
			} else {
				set("complete")
			}
			ok(reconcile())
			e = read()
			if end == "missing" {
				if e.State != "Failed" || e.Reason != "JobMissing" {
					t.Fatal(e)
				}
			} else if end == "missing-result" {
				if e.State != "Succeeded" || e.Collection != "missing" {
					t.Fatal(e)
				}
			} else {
				if e.Result == nil || *e.Result != 27 || e.Collection != "collected" {
					t.Fatal(e)
				}
				logs, err := s.Logs(ctx, "alpha", id, 1)
				ok(err)
				if !strings.Contains(logs.Text, "27") {
					t.Fatal(logs)
				}
			}
			v, err = s.Snapshot(ctx)
			ok(err)
			if v.Tenants[0].Used != 0 || v.Tenants[0].Held != 0 || creates != 1 {
				t.Fatal(v, creates)
			}
		})
	}
}
