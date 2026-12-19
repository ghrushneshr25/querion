package audit

import (
	"context"
	"sync"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Constructor builds a common audit event from provider-agnostic input.
type Constructor interface {
	Build(in Input) (Event, error)
}

// Validator validates the common audit schema.
type Validator interface {
	Validate(ev Event) error
}

// Enricher adds shared or deployment-specific information without changing the
// canonical schema.
type Enricher interface {
	Enrich(ctx context.Context, ev Event) (Event, error)
}

// Publisher publishes an event to a downstream transport/stream. Publishing is
// independent of persistence and must not mutate the event.
type Publisher interface {
	Publish(ctx context.Context, ev Event) error
}

// Persister persists an event in an audit ledger (for example PostgreSQL or an
// in-memory local ledger). Persistence is independent of provider code.
type Persister interface {
	Persist(ctx context.Context, ev Event) error
}

// MetadataEnricher enriches events with instance/deployment metadata.
type MetadataEnricher struct {
	InstanceID  func() string
	Deployment  string
	Integration models.Integration
}

func (e MetadataEnricher) Enrich(_ context.Context, ev Event) (Event, error) {
	if ev.Extended == nil {
		ev.Extended = Metadata{}
	}
	if e.InstanceID != nil {
		if id := e.InstanceID(); id != "" {
			ev.Extended["instance_id"] = id
		}
	}
	if e.Deployment != "" {
		ev.Extended["deployment"] = e.Deployment
	}
	if e.Integration.ID != "" || e.Integration.Name != "" || e.Integration.Provider != "" || e.Integration.Category != "" {
		ev.Extended["integration_id"] = e.Integration.ID
		ev.Extended["integration_name"] = e.Integration.Name
		ev.Extended["integration_provider"] = e.Integration.Provider
		ev.Extended["integration_category"] = string(e.Integration.Category)
	}
	return ev, nil
}

// Recorder orchestrates construction, validation, enrichment, publishing, and
// persistence. Persistence failures are returned to the caller so existing
// fail-closed reliability guarantees remain intact.
type Recorder struct {
	Constructor Constructor
	Validator   Validator
	Enrichers   []Enricher
	Publishers  []Publisher
	Persisters  []Persister
}

// DefaultConstructor is a Builder-compatible singleton constructor.
type defaultConstructor struct{}

func (defaultConstructor) Build(in Input) (Event, error) { return BuildEvent(in) }

// NewRecorder creates a recorder with the common builder/validator.
func NewRecorder(publishers []Publisher, persisters []Persister, enrichers ...Enricher) *Recorder {
	return &Recorder{
		Constructor: defaultConstructor{},
		Validator:   validatorFunc(Validate),
		Enrichers:   enrichers,
		Publishers:  publishers,
		Persisters:  persisters,
	}
}

type validatorFunc func(Event) error

func (f validatorFunc) Validate(ev Event) error { return f(ev) }

// Record constructs and emits one event.
func (r *Recorder) Record(ctx context.Context, in Input) (Event, error) {
	constructor := r.Constructor
	if constructor == nil {
		constructor = defaultConstructor{}
	}
	ev, err := constructor.Build(in)
	if err != nil {
		return Event{}, err
	}
	ev = Sanitize(Normalize(ev))
	if r.Validator != nil {
		if err := r.Validator.Validate(ev); err != nil {
			return Event{}, err
		}
	}
	for _, enricher := range r.Enrichers {
		if enricher == nil {
			continue
		}
		ev, err = enricher.Enrich(ctx, ev)
		if err != nil {
			return Event{}, err
		}
		ev = Sanitize(Normalize(ev))
	}
	if err := r.Emit(ctx, ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Emit publishes and persists an already-constructed event.
func (r *Recorder) Emit(ctx context.Context, ev Event) error {
	ev = Sanitize(Normalize(ev))
	if r.Validator != nil {
		if err := r.Validator.Validate(ev); err != nil {
			return err
		}
	}
	for _, publisher := range r.Publishers {
		if publisher == nil {
			continue
		}
		if err := publisher.Publish(ctx, ev); err != nil {
			return err
		}
	}
	for _, persister := range r.Persisters {
		if persister == nil {
			continue
		}
		if err := persister.Persist(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

// MemoryPersister is an in-memory bounded ledger useful for Personal edition
// and tests. It implements Persister independent of provider code.
type MemoryPersister struct {
	mu     sync.Mutex
	limit  int
	events []Event
}

// NewMemoryPersister creates a bounded in-memory persister (default 500).
func NewMemoryPersister(limit int) *MemoryPersister {
	if limit <= 0 {
		limit = 500
	}
	return &MemoryPersister{limit: limit}
}

func (m *MemoryPersister) Persist(_ context.Context, ev Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append([]Event{Normalize(ev)}, m.events...)
	if len(m.events) > m.limit {
		m.events = m.events[:m.limit]
	}
	return nil
}

// List returns stored events newest first.
func (m *MemoryPersister) List() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Event, len(m.events))
	copy(out, m.events)
	return out
}

// Len returns the number of stored events.
func (m *MemoryPersister) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.events)
}
