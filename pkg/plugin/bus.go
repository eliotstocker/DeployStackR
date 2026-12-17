package plugin

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
)

const (
	EventSchemaVersion   = "1"
	EventKindProgress    = "progress"
	EventKindEnrichment  = "enrichment"
	EventKindUIPatch     = "ui_patch"
	EventKindDiagnostic  = "diagnostic"
	EventKindCompleted   = "completed"
	EventKindError       = "error"
	EventKindReloaded    = "plugins_reloaded"
	MaxEventPayloadBytes = 64 * 1024

	defaultSubscriberCap = 64
	defaultRatePerSec    = 10.0
	defaultRateBurst     = 20.0
)

type EventTarget struct {
	Kind        string `json:"kind"` // "service" | "environment" | "version" | "deployment" | "diff" | "global"
	Service     string `json:"service,omitempty"`
	Environment string `json:"environment,omitempty"`
	Version     string `json:"version,omitempty"`
	Key         string `json:"key,omitempty"`
}

type EventEnvelope struct {
	SchemaVersion string          `json:"schema_version"`
	PluginID      string          `json:"plugin_id"`
	RunID         string          `json:"run_id,omitempty"`
	Seq           uint64          `json:"seq"`
	Timestamp     time.Time       `json:"timestamp"`
	Target        *EventTarget    `json:"target,omitempty"`
	Kind          string          `json:"kind"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

type subscriber struct {
	serviceFilter string
	ch            chan EventEnvelope
	mu            sync.Mutex
	closed        bool
}

// EventBus distributes plugin SSE events with per-plugin rate limiting and slow-client coalescing.
type EventBus struct {
	mu          sync.RWMutex
	subscribers map[*subscriber]struct{}
	limiters    map[string]*tokenBucket
	ratePerSec  float64
	burst       float64
	subCap      int
	seq         atomic.Uint64
}

func NewEventBus(ratePerSec, burst float64, subCap int) *EventBus {
	if ratePerSec <= 0 {
		ratePerSec = defaultRatePerSec
	}
	if burst <= 0 {
		burst = defaultRateBurst
	}
	if subCap <= 0 {
		subCap = defaultSubscriberCap
	}
	return &EventBus{
		subscribers: make(map[*subscriber]struct{}),
		limiters:    make(map[string]*tokenBucket),
		ratePerSec:  ratePerSec,
		burst:       burst,
		subCap:      subCap,
	}
}

// Allow checks the per-plugin token bucket. Non-throttled terminal/enrichment events can skip rate limiting.
func (b *EventBus) Allow(pluginID, kind string) bool {
	if b == nil {
		return true
	}
	if kind == EventKindCompleted || kind == EventKindError || kind == EventKindReloaded || kind == EventKindEnrichment {
		return true
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	tb, ok := b.limiters[pluginID]
	if !ok {
		b.limiters[pluginID] = &tokenBucket{
			tokens: b.burst - 1,
			last:   now,
		}
		return true
	}

	elapsed := now.Sub(tb.last).Seconds()
	tb.tokens += elapsed * b.ratePerSec
	if tb.tokens > b.burst {
		tb.tokens = b.burst
	}
	tb.last = now

	if tb.tokens < 1.0 {
		return false
	}
	tb.tokens -= 1.0
	return true
}

// Publish emits an event to matching subscribers, returning false if rate-limited.
func (b *EventBus) Publish(env EventEnvelope) bool {
	if b == nil {
		return true
	}
	if !b.Allow(env.PluginID, env.Kind) {
		return false
	}

	env.SchemaVersion = EventSchemaVersion
	env.Seq = b.seq.Add(1)
	if env.Timestamp.IsZero() {
		env.Timestamp = time.Now().UTC()
	}

	b.mu.RLock()
	subs := make([]*subscriber, 0, len(b.subscribers))
	for s := range b.subscribers {
		subs = append(subs, s)
	}
	b.mu.RUnlock()

	for _, s := range subs {
		if s.serviceFilter != "" && env.Target != nil && env.Target.Service != "" && env.Target.Service != s.serviceFilter {
			continue
		}
		s.enqueue(env)
	}
	return true
}

func (s *subscriber) enqueue(env EventEnvelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}

	select {
	case s.ch <- env:
		return
	default:
	}

	//buffer full: coalesce by draining one older non-terminal event to make room
	if isTerminalEvent(env.Kind) {
		s.dropOldestPreferringProgress()
		select {
		case s.ch <- env:
		default:
		}
		return
	}

	//for non-terminal progress/diagnostic updates, drop oldest non-terminal if present
	if s.dropOldestProgress() {
		select {
		case s.ch <- env:
		default:
		}
	}
}

func (s *subscriber) dropOldestProgress() bool {
	n := len(s.ch)
	dropped := false
	buf := make([]EventEnvelope, 0, n)
	for i := 0; i < n; i++ {
		select {
		case item := <-s.ch:
			if !dropped && !isTerminalEvent(item.Kind) {
				dropped = true
				continue
			}
			buf = append(buf, item)
		default:
		}
	}
	for _, item := range buf {
		select {
		case s.ch <- item:
		default:
		}
	}
	return dropped
}

func (s *subscriber) dropOldestPreferringProgress() {
	if s.dropOldestProgress() {
		return
	}
	select {
	case <-s.ch:
	default:
	}
}

func isTerminalEvent(kind string) bool {
	return kind == EventKindCompleted || kind == EventKindError || kind == EventKindReloaded || kind == EventKindEnrichment
}

// Subscribe creates a bounded event stream filtered optionally by service name.
func (b *EventBus) Subscribe(serviceFilter string) (<-chan EventEnvelope, func()) {
	s := &subscriber{
		serviceFilter: serviceFilter,
		ch:            make(chan EventEnvelope, b.subCap),
	}
	b.mu.Lock()
	b.subscribers[s] = struct{}{}
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		delete(b.subscribers, s)
		b.mu.Unlock()

		s.mu.Lock()
		if !s.closed {
			s.closed = true
			close(s.ch)
		}
		s.mu.Unlock()
	}
	return s.ch, cancel
}
