package app

import (
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

type LogCategory string

const (
	CategoryWorkflow   LogCategory = "workflow"
	CategoryCron       LogCategory = "cron"
	CategoryAgentAudit LogCategory = "agent_audit"
	CategoryAlert      LogCategory = "alert"
	CategoryConfig     LogCategory = "config"
	CategoryVault      LogCategory = "vault"
	CategorySystem     LogCategory = "system"
)

type LogEntry struct {
	ID        string         `json:"id"`
	Timestamp string         `json:"timestamp"`
	Category  LogCategory    `json:"category"`
	Level     string         `json:"level"`
	Source    string         `json:"source"`
	Message   string         `json:"message"`
	Meta      map[string]any `json:"meta,omitempty"`
}

const defaultLogCapacity = 500

type LogBus struct {
	mu       sync.RWMutex
	vault    *vault.Vault
	capacity int
	entries  []LogEntry
	subs     map[uint64]chan LogEntry
	nextSub  uint64
	emitFn   func(event string, data any)
}

func NewLogBus(v *vault.Vault, emitFn func(event string, data any)) *LogBus {
	return &LogBus{
		vault:    v,
		capacity: defaultLogCapacity,
		entries:  make([]LogEntry, 0, 64),
		subs:     make(map[uint64]chan LogEntry),
		emitFn:   emitFn,
	}
}

func (b *LogBus) SetEmitter(emitFn func(event string, data any)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.emitFn = emitFn
}

func (b *LogBus) Publish(category LogCategory, level, source, message string, meta map[string]any) LogEntry {
	cleanSource := source
	cleanMsg := message
	var cleanMeta map[string]any

	if b.vault != nil {
		cleanSource = b.vault.ScrubText(source)
		cleanMsg = b.vault.ScrubText(message)
		if meta != nil {
			if scrubbed, ok := b.vault.ScrubAny(meta).(map[string]any); ok {
				cleanMeta = scrubbed
			}
		}
	} else if meta != nil {
		cleanMeta = meta
	}

	if level == "" {
		level = "info"
	}
	if category == "" {
		category = CategorySystem
	}

	entry := LogEntry{
		ID:        uuid.NewString(),
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Category:  category,
		Level:     level,
		Source:    cleanSource,
		Message:   cleanMsg,
		Meta:      cleanMeta,
	}

	b.mu.Lock()
	if len(b.entries) >= b.capacity {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = entry
	} else {
		b.entries = append(b.entries, entry)
	}
	subs := make([]chan LogEntry, 0, len(b.subs))
	for _, ch := range b.subs {
		subs = append(subs, ch)
	}
	emitFn := b.emitFn
	b.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- entry:
		default:
		}
	}
	if emitFn != nil {
		emitFn("logs:entry", entry)
	}
	return entry
}

func (b *LogBus) List(category, query string, limit int) []LogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()

	cat := strings.TrimSpace(strings.ToLower(category))
	q := strings.TrimSpace(strings.ToLower(query))

	filtered := make([]LogEntry, 0, len(b.entries))
	for _, e := range b.entries {
		if cat != "" && cat != "all" && strings.ToLower(string(e.Category)) != cat {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.Source + " " + e.Message + " " + string(e.Category))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, e)
	}
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return filtered
}

func (b *LogBus) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = b.entries[:0]
}

func (b *LogBus) Subscribe() (<-chan LogEntry, func()) {
	ch := make(chan LogEntry, 64)
	b.mu.Lock()
	id := b.nextSub
	b.nextSub++
	b.subs[id] = ch
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		if existing, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(existing)
		}
		b.mu.Unlock()
	}
}
