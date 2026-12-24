package events

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/hoppermq/hopper/pkg/domain"
)

// _defaultMaxBuffer is the number of events buffered per subscriber when the
// configuration does not set one. An unbuffered channel would drop every event
// its subscriber is not already waiting for.
const _defaultMaxBuffer = 1024

// Verify at compile time that an EventBus satisfies the domain contract.
var _ domain.IEventBus = (*EventBus)(nil)

// Config holds the event bus settings.
type Config struct {
	// MaxBuffer is the number of events buffered per subscriber before new
	// ones are dropped. Zero keeps the default of 1024.
	MaxBuffer uint16 `koanf:"max_buffer"`
}

// EventBus fans events out to the subscribers of their type. The zero value is
// not usable; build one with NewEventBus.
type EventBus struct {
	cfg *Config

	// mu guards channels.
	mu       sync.RWMutex
	channels map[domain.EventType][]domain.EventChannel
}

// Option configures an EventBus during construction. It is an interface rather
// than a bare function type so that options stay comparable in tests and can
// grow behaviour later without breaking callers.
type Option interface {
	apply(eb *EventBus)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*EventBus)

func (f optionFunc) apply(eb *EventBus) { f(eb) }

// WithConfig sets the event bus configuration. It is required: NewEventBus
// fails when no configuration is provided.
func WithConfig(cfg *Config) Option {
	return optionFunc(func(eb *EventBus) {
		eb.cfg = cfg
	})
}

// NewEventBus builds an EventBus from opts. It returns an error when a required
// option is missing.
func NewEventBus(opts ...Option) (*EventBus, error) {
	eb := &EventBus{channels: make(map[domain.EventType][]domain.EventChannel)}
	for _, opt := range opts {
		opt.apply(eb)
	}

	if eb.cfg == nil {
		return nil, errors.New("event bus: config is required")
	}

	return eb, nil
}

// Subscribe a service to a related topic.
func (eb *EventBus) Subscribe(eventType string) <-chan domain.Event {
	eb.mu.Lock()
	defer eb.mu.Unlock()

	ch := make(chan domain.Event, eb.maxBuffer())
	eb.channels[domain.EventType(eventType)] = append(eb.channels[domain.EventType(eventType)], ch)

	return ch
}

// Publish a message to a given topic to all subscribers.
func (eb *EventBus) Publish(ctx context.Context, event domain.Event) error {
	subs := eb.getSubscribers(event.GetType())

	if len(subs) == 0 {
		return nil
	}

	var dropped int

	for _, sub := range subs {
		select {
		case sub <- event:
		default:
			dropped++
		case <-ctx.Done():
			return fmt.Errorf("publish %s: %w", event.GetType(), ctx.Err())
		}
	}

	if dropped > 0 {
		return domain.ErrInvalidHeader
	}

	return nil
}

func (eb *EventBus) maxBuffer() uint16 {
	if eb.cfg.MaxBuffer == 0 {
		return _defaultMaxBuffer
	}

	return eb.cfg.MaxBuffer
}

func (eb *EventBus) getSubscribers(eventType domain.EventType) []domain.EventChannel {
	eb.mu.RLock()
	defer eb.mu.RUnlock()

	subs, ok := eb.channels[eventType]
	if !ok {
		return nil
	}

	return subs
}
