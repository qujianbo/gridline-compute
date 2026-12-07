// Package scheduler runs the fixed local CPU baseline for queue integration.
package scheduler

import (
	"context"
	"gridline/platform/internal/ledger"
	"log/slog"
	"time"
)

func Run(ctx context.Context, s *ledger.Store, wake <-chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := step(ctx, s); err != nil && ctx.Err() == nil {
			slog.Error("local scheduler", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-wake:
		}
	}
}
func step(ctx context.Context, s *ledger.Store) error {
	now := time.Now()
	if err := s.Admit(ctx, now); err != nil {
		return err
	}
	jobs, err := s.LocalReady(ctx, now)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		failed := job.Parameters.FailFirst && job.Attempt == 1
		var dot int64
		if !failed {
			for range job.Parameters.N {
				dot += 1 * 1
			}
		}
		if err := s.Finish(ctx, job.ID, dot, failed, time.Now()); err != nil {
			return err
		}
	}
	if len(jobs) > 0 {
		return s.Admit(ctx, time.Now())
	}
	return nil
}
