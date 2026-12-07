package ledger_test

import (
	"context"
	"errors"
	"gridline/platform/internal/ledger"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueueRestartDrainAndPriority(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	open := func() *ledger.Store {
		t.Helper()
		s, e := ledger.Open(ctx, path)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.DB.Close() })
		return s
	}
	s := open()
	ok := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ok(s.Bootstrap(ctx, strings.Repeat("a", 32), strings.Repeat("m", 32), 3))
	_, e := s.Set(ctx, "admin", "alpha", 1, 2)
	ok(e)
	now := time.Now()
	input := ledger.Submission{Name: "dot", Slots: 2, Memory: 64, CPU: 100, Priority: 1, Parameters: ledger.Parameters{N: 500}}
	submit := func(key string, slots, priority int) string {
		t.Helper()
		in := input
		in.Slots = slots
		in.Priority = priority
		id, e := s.Submit(ctx, "alpha", "member", key, in)
		ok(e)
		return id
	}
	state := func(id string) string {
		t.Helper()
		items, e := s.Executions(ctx, "alpha", id, 10, 0)
		ok(e)
		return items[len(items)-1].State
	}
	first := submit("first", 2, 1)
	if submit("first", 2, 1) != first {
		t.Fatal("idempotent replay created another task")
	}
	changed := input
	changed.Name = "different"
	_, e = s.Submit(ctx, "alpha", "member", "first", changed)
	if !errors.Is(e, ledger.ErrIdempotency) {
		t.Fatal(e)
	}
	ok(s.Admit(ctx, now))
	low := submit("low", 1, 0)
	high := submit("high", 1, 2)
	zero := submit("zero", 0, 1)
	cancel := submit("cancel", 1, 1)
	ok(s.Transition(ctx, "alpha", cancel, 1, false))
	ok(s.Admit(ctx, now))
	if state(high) != "Queued" || state(low) != "Queued" || state(zero) != "Dispatching" || state(cancel) != "Cancelled" {
		t.Fatal("unexpected admission")
	}
	jobs, e := s.LocalReady(ctx, now)
	ok(e)
	if len(jobs) != 2 {
		t.Fatal(jobs)
	}
	v, e := s.Set(ctx, "admin", "alpha", 2, 1)
	ok(e)
	if v.Tenants[0].Held != 2 {
		t.Fatal(v)
	}
	ok(s.DB.Close())
	s = open()
	ok(s.Admit(ctx, now))
	v, e = s.Snapshot(ctx)
	ok(e)
	if v.Tenants[0].Used != 2 || state(first) != "Running" {
		t.Fatal(v)
	}
	for _, job := range jobs {
		ok(s.Finish(ctx, job.ID, 500, false, now))
		ok(s.Finish(ctx, job.ID, 500, false, now))
	}
	v, e = s.Snapshot(ctx)
	ok(e)
	if v.Version != 4 || v.Tenants[0].Held != 1 || v.Tenants[0].Used != 0 {
		t.Fatal(v)
	}
	ok(s.Admit(ctx, now))
	if state(high) != "Dispatching" || state(low) != "Queued" {
		t.Fatal("priority violated")
	}
	jobs, e = s.LocalReady(ctx, now)
	ok(e)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	ok(s.Finish(ctx, jobs[0].ID, 0, true, now))
	ok(s.Transition(ctx, "alpha", high, 1, true))
	if e = s.Transition(ctx, "alpha", high, 1, true); !errors.Is(e, ledger.ErrState) {
		t.Fatal(e)
	}
	history, e := s.Executions(ctx, "alpha", high, 10, 0)
	ok(e)
	if len(history) != 2 || history[0].State != "Failed" || history[1].State != "Queued" {
		t.Fatal(history)
	}
}

func TestCancelRacesAdmission(t *testing.T) {
	ctx := context.Background()
	s, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if err = s.Bootstrap(ctx, strings.Repeat("a", 32), strings.Repeat("m", 32), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Set(ctx, "admin", "alpha", 1, 1); err != nil {
		t.Fatal(err)
	}
	in := ledger.Submission{Name: "race", Parameters: ledger.Parameters{N: 1}, Slots: 1, CPU: 1, Memory: 1}
	id, err := s.Submit(ctx, "alpha", "member", "one", in)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	cancelled := make(chan error, 1)
	admitted := make(chan error, 1)
	go func() { <-start; cancelled <- s.Transition(ctx, "alpha", id, 1, false) }()
	go func() { <-start; admitted <- s.Admit(ctx, time.Now()) }()
	close(start)
	cancelErr := <-cancelled
	if err = <-admitted; err != nil {
		t.Fatal(err)
	}
	var state string
	var reserved int
	if err = s.DB.QueryRow("SELECT state,reserved_at IS NOT NULL FROM attempts WHERE task_id=?", id).Scan(&state, &reserved); err != nil {
		t.Fatal(err)
	}
	if !(cancelErr == nil && state == "Cancelled" && reserved == 0 || errors.Is(cancelErr, ledger.ErrState) && state == "Dispatching" && reserved == 1) {
		t.Fatalf("unexpected cancel/admit outcome: %v, %s, reserved=%d", cancelErr, state, reserved)
	}
}
