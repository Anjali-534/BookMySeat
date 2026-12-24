// Package jobs runs background work: durable queued jobs (from the jobs
// table) and periodic tasks. Phase 1 adds expire_holds (every 30 s), refunds,
// show-cancellation fan-out, Route transfers and settlements on top of this runner.
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
)

type Handler func(ctx context.Context, payload json.RawMessage) error

type periodic struct {
	name  string
	every time.Duration
	fn    func(ctx context.Context) error
}

type Runner struct {
	q        *db.Queries
	log      *slog.Logger
	handlers map[string]Handler
	periodic []periodic
	poll     time.Duration
}

func NewRunner(pool *pgxpool.Pool, log *slog.Logger) *Runner {
	return &Runner{q: db.New(pool), log: log, handlers: map[string]Handler{}, poll: 2 * time.Second}
}

func (r *Runner) Handle(kind string, h Handler) { r.handlers[kind] = h }

func (r *Runner) Every(name string, every time.Duration, fn func(ctx context.Context) error) {
	r.periodic = append(r.periodic, periodic{name, every, fn})
}

// Run blocks until ctx is cancelled, then waits for in-flight work.
func (r *Runner) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, p := range r.periodic {
		wg.Add(1)
		go func(p periodic) {
			defer wg.Done()
			t := time.NewTicker(p.every)
			defer t.Stop()
			r.runPeriodic(ctx, p) // once at startup
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					r.runPeriodic(ctx, p)
				}
			}
		}(p)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(r.poll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				r.drain(ctx)
			}
		}
	}()
	wg.Wait()
}

func (r *Runner) runPeriodic(ctx context.Context, p periodic) {
	defer func() {
		if v := recover(); v != nil {
			r.log.Error("periodic task panic", "task", p.name, "panic", v)
		}
	}()
	start := time.Now()
	if err := p.fn(ctx); err != nil && ctx.Err() == nil {
		r.log.Error("periodic task failed", "task", p.name, "err", err)
		return
	}
	r.log.Debug("periodic task ok", "task", p.name, "duration_ms", time.Since(start).Milliseconds())
}

func (r *Runner) drain(ctx context.Context) {
	jobs, err := r.q.ClaimJobs(ctx, 20)
	if err != nil {
		if ctx.Err() == nil {
			r.log.Error("claim jobs", "err", err)
		}
		return
	}
	for _, j := range jobs {
		r.exec(ctx, j)
	}
}

func (r *Runner) exec(ctx context.Context, j db.ClaimJobsRow) {
	h, ok := r.handlers[j.Kind]
	var err error
	if !ok {
		err = fmt.Errorf("no handler for job kind %q", j.Kind)
	} else {
		func() {
			defer func() {
				if v := recover(); v != nil {
					err = fmt.Errorf("panic: %v", v)
				}
			}()
			err = h(ctx, j.Payload)
		}()
	}
	if err == nil {
		if e := r.q.MarkJobDone(ctx, j.ID); e != nil {
			r.log.Error("mark job done", "id", j.ID, "err", e)
		}
		return
	}
	backoff := time.Duration(1<<min(j.Attempts, 10)) * time.Second // 2s … ~17min
	msg := err.Error()
	r.log.Warn("job failed", "id", j.ID, "kind", j.Kind, "attempt", j.Attempts, "err", msg)
	if e := r.q.MarkJobFailed(ctx, db.MarkJobFailedParams{ID: j.ID, LastError: &msg, RetryAt: time.Now().Add(backoff)}); e != nil {
		r.log.Error("mark job failed", "id", j.ID, "err", e)
	}
}
