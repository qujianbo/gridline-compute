package ledger

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Parameters struct {
	N         int64 `json:"n"`
	Seconds   int   `json:"duration_seconds"`
	FailFirst bool  `json:"fail_first"`
}
type Submission struct {
	Name       string     `json:"name"`
	Parameters Parameters `json:"parameters"`
	CPU        int        `json:"cpu_m"`
	Memory     int        `json:"memory_mib"`
	Slots      int        `json:"gpu_count"`
	Priority   int        `json:"priority"`
}

var ErrIdempotency = errors.New("IDEMPOTENCY_CONFLICT")
var ErrState = errors.New("STATE_CONFLICT")

type Execution struct {
	Payload  json.RawMessage `json:"result_payload,omitempty"`
	Created  int64           `json:"created_at"`
	Queued   int64           `json:"queued_at"`
	Reserved *int64          `json:"reserved_at"`
	Started  *int64          `json:"started_at"`
	Finished *int64          `json:"finished_at"`
	CPU      int             `json:"cpu_m"`
	Memory   int             `json:"memory_mib"`
	ExitCode *int            `json:"exit_code"`

	Executor        string `json:"executor"`
	Job             string `json:"job_name,omitempty"`
	Pod             string `json:"pod_name,omitempty"`
	Node            string `json:"node_name,omitempty"`
	Observed        *int64 `json:"observed_at,omitempty"`
	Collection      string `json:"result_status"`
	CollectionError string `json:"result_error,omitempty"`

	ID       string `json:"task_id"`
	Name     string `json:"name"`
	Number   int    `json:"attempt_no"`
	State    string `json:"state"`
	Slots    int    `json:"gpu_count"`
	Priority int    `json:"priority"`
	Reason   string `json:"reason"`
	Result   *int64 `json:"result"`
}

func (s *Store) Submit(ctx context.Context, tenant, user, key string, in Submission) (string, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(body)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var id string
	var saved []byte
	err = tx.QueryRowContext(ctx, "SELECT task_id,request_sha256 FROM tasks WHERE tenant_id=? AND idempotency_key=?", tenant, key).Scan(&id, &saved)
	if err == nil {
		if !bytes.Equal(saved, hash[:]) {
			return "", ErrIdempotency
		}
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var raw [12]byte
	rand.Read(raw[:])
	id = hex.EncodeToString(raw[:])
	params, _ := json.Marshal(in.Parameters)
	now := time.Now().UnixMilli()
	_, err = tx.ExecContext(ctx, "INSERT INTO tasks VALUES(?,?,?,?,?,?,'dot',?,?,?,?,?,?)", id, tenant, user, key, hash[:], in.Name, string(params), in.CPU, in.Memory, in.Slots, in.Priority, now)
	if err != nil {
		return "", err
	}
	if err = enqueue(ctx, tx, id, tenant, 1, now); err != nil {
		return "", err
	}
	return id, tx.Commit()
}
func enqueue(ctx context.Context, tx *sql.Tx, id, tenant string, n int, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO attempts(task_id,attempt_no,state,queued_at,namespace,job_name)
 SELECT ?,?,'Queued',?,namespace,? FROM tenants WHERE tenant_id=?`, id, n, at, fmt.Sprintf("dot-%s-%d", id, n), tenant)
	return err
}

// For the list return the latest attempt; for detail return all attempts in order.
func (s *Store) Executions(ctx context.Context, tenant, id string, limit, offset int, filters ...string) ([]Execution, error) {
	query := `SELECT t.task_id,t.name,a.attempt_no,a.state,t.gpu_count,t.priority,COALESCE(a.reason,''),json_extract(a.result_json,'$.result'),a.executor,CASE WHEN a.job_uid IS NOT NULL THEN a.job_name ELSE '' END,COALESCE(a.pod_name,''),COALESCE(a.node_name,''),a.observed_at,a.result_status,COALESCE(a.result_error,''),t.created_at,a.queued_at,a.reserved_at,a.started_at,a.finished_at,t.cpu_m,t.memory_mib,a.exit_code,a.result_json
 FROM tasks t JOIN attempts a USING(task_id) WHERE t.tenant_id=?`
	args := []any{tenant}
	if id != "" {
		query += " AND t.task_id=? ORDER BY a.attempt_no"
		args = append(args, id)
	} else {
		if len(filters) > 0 && filters[0] != "" {
			query += " AND a.state=?"
			args = append(args, filters[0])
		}
		query += ` AND a.attempt_no=(SELECT max(x.attempt_no) FROM attempts x WHERE x.task_id=t.task_id)
 ORDER BY t.created_at DESC,t.task_id LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Execution{}
	for rows.Next() {
		var e Execution
		var payload sql.NullString
		if err = rows.Scan(&e.ID, &e.Name, &e.Number, &e.State, &e.Slots, &e.Priority, &e.Reason, &e.Result, &e.Executor, &e.Job, &e.Pod, &e.Node, &e.Observed, &e.Collection, &e.CollectionError, &e.Created, &e.Queued, &e.Reserved, &e.Started, &e.Finished, &e.CPU, &e.Memory, &e.ExitCode, &payload); err != nil {
			return nil, err
		}
		if payload.Valid {
			e.Payload = json.RawMessage(payload.String)
		}
		items = append(items, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if id != "" && len(items) == 0 {
		return nil, sql.ErrNoRows
	}
	return items, nil
}
func (s *Store) Transition(ctx context.Context, tenant, id string, expected int, retry bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	var state string
	err = tx.QueryRowContext(ctx, `SELECT a.attempt_no,a.state FROM attempts a JOIN tasks t USING(task_id) WHERE t.tenant_id=? AND t.task_id=? ORDER BY a.attempt_no DESC LIMIT 1`, tenant, id).Scan(&n, &state)
	if err != nil {
		return err
	}
	if expected != n {
		return ErrState
	}
	now := time.Now().UnixMilli()
	if retry {
		if state != "Failed" {
			return ErrState
		}
		err = enqueue(ctx, tx, id, tenant, n+1, now)
	} else {
		if state != "Queued" {
			return ErrState
		}
		_, err = tx.ExecContext(ctx, "UPDATE attempts SET state='Cancelled',finished_at=?,reason=NULL,result_status='skipped' WHERE task_id=? AND attempt_no=?", now, id, n)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
