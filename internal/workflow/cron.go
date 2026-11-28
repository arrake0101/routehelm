package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type CronSchedule struct {
	Expr    string
	minutes [60]bool
	hours   [24]bool
	dom     [32]bool // 1..31
	months  [13]bool // 1..12
	dow     [7]bool  // 0..6 (0=Sunday)
}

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

func (c *CronSchedule) NextAfter(after time.Time) (time.Time, error) {
	if c == nil {
		return time.Time{}, ErrInvalidCron
	}
	cur := after.Truncate(time.Minute).Add(time.Minute)
	limit := cur.Add(366 * 24 * time.Hour)
	for !cur.After(limit) {
		if c.Matches(cur) {
			return cur, nil
		}
		cur = cur.Add(time.Minute)
	}
	return time.Time{}, fmt.Errorf("%w: no matching timestamp within 1 year", ErrInvalidCron)
}
