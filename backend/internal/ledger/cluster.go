package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type ClusterJob struct {
	ID                                 int64
	Task, Tenant, Namespace, Name, UID string
	Number, Slots, CPU, Memory         int
	Params                             Parameters
}

func (s *Store) ClusterActive(ctx context.Context) ([]ClusterJob, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.attempt_id,t.task_id,t.tenant_id,a.namespace,a.job_name,COALESCE(a.job_uid,''),a.attempt_no,t.gpu_count,t.cpu_m,t.memory_mib,t.parameters_json
 FROM attempts a JOIN tasks t USING(task_id) WHERE executor='kubernetes' AND reserved_at IS NOT NULL AND released_at IS NULL ORDER BY a.attempt_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []ClusterJob
	for rows.Next() {
		var j ClusterJob
		var raw string
		if err := rows.Scan(&j.ID, &j.Task, &j.Tenant, &j.Namespace, &j.Name, &j.UID, &j.Number, &j.Slots, &j.CPU, &j.Memory, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &j.Params); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

type Observation struct {
	State, UID, Pod, Node, Reason, Collection, ResultError string
	Logs                                                   *string
	LogError                                               string
	StartTime                                              *time.Time
	Exit                                                   *int32
	Result                                                 json.RawMessage
}

func (s *Store) Observe(ctx context.Context, j ClusterJob, o Observation, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	terminal := o.State == "Failed" || o.State == "Succeeded"
	var end, started, payload any
	if terminal {
		end = now.UnixMilli()
	}
	if o.StartTime != nil {
		started = o.StartTime.UnixMilli()
	} else if o.State == "Running" {
		started = now.UnixMilli()
	}
	if len(o.Result) > 0 {
		payload = string(o.Result)
	}
	if o.Collection == "" {
		o.Collection = "pending"
	}
	res, err := tx.ExecContext(ctx, `UPDATE attempts SET state=?,job_uid=COALESCE(NULLIF(?,''),job_uid),pod_name=COALESCE(NULLIF(?,''),pod_name),node_name=COALESCE(NULLIF(?,''),node_name),observed_at=?,started_at=COALESCE(started_at,?),reason=?,log_tail=COALESCE(?,log_tail),log_error=?,exit_code=?,finished_at=?,released_at=?,result_status=?,result_json=?,result_error=?
 WHERE attempt_id=? AND executor='kubernetes' AND reserved_at IS NOT NULL AND released_at IS NULL AND (job_uid IS NULL OR job_uid=?)`, o.State, o.UID, o.Pod, o.Node, now.UnixMilli(), started, o.Reason, o.Logs, o.LogError, o.Exit, end, end, o.Collection, payload, o.ResultError, j.ID, o.UID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if terminal {
		if err = drain(ctx, tx, j.Tenant, j.ID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) RememberJob(ctx context.Context, id int64, uid string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE attempts SET job_uid=? WHERE attempt_id=? AND job_uid IS NULL AND executor='kubernetes' AND released_at IS NULL`, uid, id)
	return err
}

type Logs struct {
	Text     string `json:"text"`
	Reason   string `json:"reason"`
	Observed *int64 `json:"observed_at"`
}

func (s *Store) Logs(ctx context.Context, tenant, task string, attempt int) (Logs, error) {
	var l Logs
	var logs sql.NullString
	var mode string
	err := s.DB.QueryRowContext(ctx, `SELECT a.executor,a.log_tail,COALESCE(a.log_error,''),a.observed_at FROM tasks t JOIN attempts a USING(task_id) WHERE t.tenant_id=? AND t.task_id=? AND a.attempt_no=?`, tenant, task, attempt).Scan(&mode, &logs, &l.Reason, &l.Observed)
	l.Text = logs.String
	if !logs.Valid && l.Reason == "" {
		if mode == "local" {
			l.Reason = "本次执行尚无容器日志"
		} else {
			l.Reason = "尚未采集到 Pod 日志"
		}
	}
	return l, err
}
