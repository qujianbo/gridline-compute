package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Admit holds the same SQLite write lock as Set. Under a hard allocation,
// decisions for one tenant never reduce another tenant's available slots.
func (s *Store) Admit(ctx context.Context, now time.Time) error {
	return s.AdmitFor(ctx, now, "local")
}

func (s *Store) AdmitFor(ctx context.Context, now time.Time, mode string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := snapshot(ctx, tx)
	if err != nil {
		return err
	}
	available := map[string]int64{}
	for _, t := range v.Tenants {
		available[t.ID] = max(0, t.Target-t.Used)
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.attempt_id,t.tenant_id,t.gpu_count,COALESCE(a.reason,'') FROM attempts a JOIN tasks t USING(task_id)
 WHERE a.state='Queued' ORDER BY t.priority DESC,a.attempt_id`)
	if err != nil {
		return err
	}
	type candidate struct {
		id     int64
		tenant string
		slots  int64
		reason string
	}
	var queue []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.tenant, &c.slots, &c.reason); err != nil {
			rows.Close()
			return err
		}
		queue = append(queue, c)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, c := range queue {
		left := available[c.tenant]
		if c.slots > left {
			reason := fmt.Sprintf("需要 %d 槽，可用 %d 槽", c.slots, left)
			if reason == c.reason {
				continue
			}
			_, err = tx.ExecContext(ctx, "UPDATE attempts SET reason=? WHERE attempt_id=?", reason, c.id)
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE attempts SET state='Dispatching',reserved_at=?,executor=?,reason=NULL WHERE attempt_id=? AND state='Queued'", now.UnixMilli(), mode, c.id)
			available[c.tenant] -= c.slots
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

type LocalJob struct {
	ID         int64
	Attempt    int
	Parameters Parameters
}

// Persist the start time so a delayed local job remains eligible after restart.
func (s *Store) LocalReady(ctx context.Context, now time.Time) ([]LocalJob, error) {
	_, err := s.DB.ExecContext(ctx, "UPDATE attempts SET state='Running',started_at=?,observed_at=? WHERE state='Dispatching' AND executor='local'", now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT a.attempt_id,a.attempt_no,t.parameters_json FROM attempts a JOIN tasks t USING(task_id)
 WHERE a.executor='local' AND a.state='Running' AND a.started_at + json_extract(t.parameters_json,'$.duration_seconds')*1000 <= ? ORDER BY a.attempt_id LIMIT 32`, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []LocalJob
	for rows.Next() {
		var j LocalJob
		var raw string
		if err = rows.Scan(&j.ID, &j.Attempt, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &j.Parameters); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
func (s *Store) Finish(ctx context.Context, id int64, result int64, failed bool, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tenant, state string
	err = tx.QueryRowContext(ctx, "SELECT t.tenant_id,a.state FROM attempts a JOIN tasks t USING(task_id) WHERE attempt_id=? AND executor='local'", id).Scan(&tenant, &state)
	if err != nil {
		return err
	}
	if state != "Running" {
		return nil
	}
	terminal, collection, exit := "Succeeded", "collected", 0
	var payload, reason any
	if failed {
		terminal, collection, exit = "Failed", "skipped", 1
		reason = "首次执行模拟失败"
	} else {
		payload = fmt.Sprintf(`{"result":%d,"execution_backend":"local_cpu"}`, result)
	}
	_, err = tx.ExecContext(ctx, `UPDATE attempts SET state=?,result_status=?,exit_code=?,reason=?,result_json=?,observed_at=?,finished_at=?,released_at=? WHERE attempt_id=?`, terminal, collection, exit, reason, payload, now.UnixMilli(), now.UnixMilli(), now.UnixMilli(), id)
	if err != nil {
		return err
	}
	if err = drain(ctx, tx, tenant, id, now); err != nil {
		return err
	}
	return tx.Commit()
}
func drain(ctx context.Context, tx *sql.Tx, tenant string, id int64, now time.Time) error {
	v, err := snapshot(ctx, tx)
	if err != nil {
		return err
	}
	t, _ := v.Tenant(tenant)
	next := max(t.Target, t.Used)
	if next >= t.Held {
		return nil
	}
	before, _ := json.Marshal(t)
	t.Held = next
	after, _ := json.Marshal(t)
	if _, err = tx.ExecContext(ctx, "UPDATE tenant_allocations SET held_slots=? WHERE tenant_id=?", next, tenant); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE cluster_capacity SET version=version+1 WHERE singleton=1"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO capacity_changes(version,changed_at,tenant_id,trigger_attempt_id,source,before_json,after_json) VALUES(?,?,?,?,'drain',?,?)`, v.Version+1, now.UnixMilli(), tenant, id, string(before), string(after))
	return err
}
