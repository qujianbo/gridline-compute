package ledger

import (
	"context"
	"fmt"
	"strings"
)

// Latest attempts count tasks, including a task retried after failure only once.
const latest = " FROM tasks t JOIN attempts a USING(task_id) WHERE a.attempt_no=(SELECT max(x.attempt_no) FROM attempts x WHERE x.task_id=t.task_id)"

type Overview struct {
	States map[string]int `json:"states"`
	Days   map[string]int `json:"days_utc"`
}

func (s *Store) Overview(ctx context.Context, tenant string) (Overview, error) {
	out := Overview{States: map[string]int{}, Days: map[string]int{}}
	rows, err := s.DB.QueryContext(ctx, "SELECT a.state,CASE WHEN t.created_at>=unixepoch('now','start of day','-6 days')*1000 THEN date(t.created_at/1000,'unixepoch') ELSE '' END,count(*)"+latest+" AND t.tenant_id=? GROUP BY 1,2", tenant)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var state, day string
		var n int
		if err := rows.Scan(&state, &day, &n); err != nil {
			return out, err
		}
		out.States[state] += n
		if day != "" {
			out.Days[day] += n
		}
	}
	return out, rows.Err()
}
func (s *Store) Metrics(ctx context.Context) (string, error) {
	var out strings.Builder
	v, err := s.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&out, "# TYPE gridline_capacity_slots gauge\ngridline_capacity_slots %d\n", v.Capacity)
	for _, t := range v.Tenants {
		fmt.Fprintf(&out, "gridline_allocated_slots{tenant=%q} %d\ngridline_reserved_slots{tenant=%q} %d\n", t.ID, t.Held, t.ID, t.Used)
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT a.state,count(*)"+latest+" GROUP BY a.state")
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var state string
		var n int
		if err = rows.Scan(&state, &n); err != nil {
			rows.Close()
			return "", err
		}
		fmt.Fprintf(&out, "gridline_tasks{state=%q} %d\n", state, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT CASE WHEN t.gpu_count=0 THEN 'cpu' ELSE 'simulated_gpu' END,
 SUM(a.reserved_at-a.queued_at)/1000.0, count(a.reserved_at),COALESCE(SUM(a.finished_at-a.started_at),0)/1000.0,count(a.finished_at-a.started_at)
 FROM attempts a JOIN tasks t USING(task_id) WHERE reserved_at IS NOT NULL GROUP BY 1`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var class string
		var wait, run float64
		var w, r int
		if err = rows.Scan(&class, &wait, &w, &run, &r); err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "gridline_queue_seconds_sum{class=%q} %g\ngridline_queue_seconds_count{class=%q} %d\ngridline_execution_seconds_sum{class=%q} %g\ngridline_execution_seconds_count{class=%q} %d\n", class, wait, class, w, class, run, class, r)
	}
	return out.String(), rows.Err()
}
