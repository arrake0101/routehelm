package flow

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CronSchedule is a zero-dependency pure-Go 5-field cron schedule evaluator.
type CronSchedule struct {
	Expr    string
	minutes [60]bool
	hours   [24]bool
	dom     [32]bool // 1..31
	months  [13]bool // 1..12
	dow     [7]bool  // 0..6 (0=Sunday)
}

// ParseCron parses standard 5-field cron expressions and @hourly/@daily/@weekly/@monthly macros.
func ParseCron(expr string) (*CronSchedule, error) {
	raw := strings.TrimSpace(expr)
	switch strings.ToLower(raw) {
	case "@hourly":
		raw = "0 * * * *"
	case "@daily", "@midnight":
		raw = "0 0 * * *"
	case "@weekly":
		raw = "0 0 * * 0"
	case "@monthly":
		raw = "0 0 1 * *"
	}

	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: expected 5 fields in %q", ErrInvalidCron, expr)
	}

	cs := &CronSchedule{Expr: strings.TrimSpace(expr)}
	if err := parseCronField(fields[0], 0, 59, cs.minutes[:]); err != nil {
		return nil, fmt.Errorf("%w (minute): %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[1], 0, 23, cs.hours[:]); err != nil {
		return nil, fmt.Errorf("%w (hour): %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[2], 1, 31, cs.dom[:]); err != nil {
		return nil, fmt.Errorf("%w (day-of-month): %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[3], 1, 12, cs.months[:]); err != nil {
		return nil, fmt.Errorf("%w (month): %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[4], 0, 6, cs.dow[:]); err != nil {
		return nil, fmt.Errorf("%w (day-of-week): %v", ErrInvalidCron, err)
	}
	return cs, nil
}

func parseCronField(field string, minVal, maxVal int, target []bool) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty list segment")
		}
		step := 1
		rangePart := part
		hasStep := false
		if slash := strings.IndexByte(part, '/'); slash >= 0 {
			hasStep = true
			rangePart = part[:slash]
			stepStr := part[slash+1:]
			s, err := strconv.Atoi(stepStr)
			if err != nil || s <= 0 {
				return fmt.Errorf("invalid step %q", stepStr)
			}
			step = s
		}

		start, end := minVal, maxVal
		if rangePart != "*" {
			if dash := strings.IndexByte(rangePart, '-'); dash >= 0 {
				a, err1 := strconv.Atoi(rangePart[:dash])
				b, err2 := strconv.Atoi(rangePart[dash+1:])
				if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
					return fmt.Errorf("invalid range %q", rangePart)
				}
				start, end = a, b
			} else {
				v, err := strconv.Atoi(rangePart)
				if err != nil || v < minVal || v > maxVal {
					return fmt.Errorf("value %q out of range [%d..%d]", rangePart, minVal, maxVal)
				}
				start = v
				if hasStep {
					end = maxVal
				} else {
					end = v
				}
			}
		}
		for v := start; v <= end; v += step {
			target[v] = true
		}
	}
	return nil
}

// Matches reports whether t satisfies this cron schedule.
func (c *CronSchedule) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	return c.minutes[t.Minute()] &&
		c.hours[t.Hour()] &&
		c.dom[t.Day()] &&
		c.months[int(t.Month())] &&
		c.dow[int(t.Weekday())]
}

// NextAfter computes the earliest matching minute strictly after after (bounded to 1 year).
func (c *CronSchedule) NextAfter(after time.Time) (time.Time, error) {
	if c == nil {
		return time.Time{}, ErrInvalidCron
	}
	cur := after.Truncate(time.Minute).Add(time.Minute)
	limit := cur.AddDate(1, 0, 0)
	for cur.Before(limit) {
		if c.Matches(cur) {
			return cur, nil
		}
		cur = cur.Add(time.Minute)
	}
	return time.Time{}, fmt.Errorf("%w: no match within 1 year for %q", ErrInvalidCron, c.Expr)
}

// Scheduler evaluates enabled FlowSchedules from SQLite and fires trusted flows through Runner.
type Scheduler struct {
	runner       *Runner
	store        FlowStorePort
	tickInterval time.Duration
	nowFn        func() time.Time

	mu        sync.Mutex
	running   bool
	cancel    context.CancelFunc
	done      chan struct{}
	lastFired map[string]string // scheduleID -> "2006-01-02T15:04"
}

// NewScheduler creates a Flow Cron scheduler backed by Runner and FlowStorePort.
func NewScheduler(runner *Runner, store FlowStorePort) *Scheduler {
	return &Scheduler{
		runner:       runner,
		store:        store,
		tickInterval: 30 * time.Second,
		nowFn:        time.Now,
		lastFired:    make(map[string]string),
	}
}

// SetTickInterval overrides the polling cadence (primarily for fast unit tests).
func (s *Scheduler) SetTickInterval(d time.Duration) {
	s.mu.Lock()
	if d > 0 {
		s.tickInterval = d
	}
	s.mu.Unlock()
}

// SetNowFunc overrides the clock (primarily for deterministic unit tests).
func (s *Scheduler) SetNowFunc(fn func() time.Time) {
	s.mu.Lock()
	if fn != nil {
		s.nowFn = fn
	}
	s.mu.Unlock()
}

// Start launches the background scheduler loop. Safe to call once; Stop() terminates cleanly.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.running = true
	s.cancel = cancel
	s.done = make(chan struct{})
	interval := s.tickInterval
	s.mu.Unlock()

	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.TickOnce(runCtx)
			}
		}
	}()
}

// Stop stops the scheduler loop and waits for exit.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	cancel := s.cancel
	done := s.done
	s.running = false
	s.mu.Unlock()

	cancel()
	<-done
}

// TickOnce evaluates all enabled schedules at the current clock minute and triggers matching Runbooks directly.
func (s *Scheduler) TickOnce(ctx context.Context) []string {
	if s.runner == nil || s.store == nil {
		return nil
	}
	s.mu.Lock()
	now := s.nowFn().UTC()
	s.mu.Unlock()
	minuteKey := now.Format("2006-01-02T15:04")

	schedules, err := s.store.ListSchedules(ctx, "")
	if err != nil {
		return nil
	}
	var fired []string
	for _, sched := range schedules {
		if !sched.Enabled {
			continue
		}
		cs, perr := ParseCron(sched.CronExpr)
		if perr != nil {
			continue
		}
		if !cs.Matches(now) {
			continue
		}
		s.mu.Lock()
		if s.lastFired[sched.ID] == minuteKey {
			s.mu.Unlock()
			continue
		}
		s.lastFired[sched.ID] = minuteKey
		s.mu.Unlock()

		opts := RunOptions{
			Slug:          sched.Slug,
			TriggerSource: "cron",
		}
		if sched.Binding != nil {
			opts.HostIDs = append([]string(nil), sched.Binding.HostIDs...)
			opts.Params = sched.Binding.Params
			opts.CanaryFirst = false // unattended cron runs never block on interactive canary modal
		}

		if _, herr := s.runner.ResolveTargetHosts(ctx, sched.Slug, opts.HostIDs, ""); herr != nil {
			if s.runner.emit != nil {
				s.runner.emit("flow:cron_skipped", map[string]any{
					"scheduleId": sched.ID,
					"slug":       sched.Slug,
					"reason":     herr.Error(),
				})
			}
			continue
		}

		res, rerr := s.runner.Execute(ctx, opts)
		if rerr != nil {
			if s.runner.emit != nil {
				s.runner.emit("flow:cron_skipped", map[string]any{
					"scheduleId": sched.ID,
					"slug":       sched.Slug,
					"reason":     rerr.Error(),
				})
			}
			continue
		}
		sched.LastRunAt = now.Format(time.RFC3339)
		if nextAt, nerr := cs.NextAfter(now); nerr == nil {
			sched.NextRunAt = nextAt.Format(time.RFC3339)
		}
		_ = s.store.SaveSchedule(ctx, sched)
		fired = append(fired, res.Run.ID)
	}
	return fired
}
