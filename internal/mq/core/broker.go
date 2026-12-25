// Package core provides the core components of the HopperMQ system, including the
// Broker.
package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/hoppermq/hopper/internal/mq/core/client"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/container"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/serializer"
	"github.com/hoppermq/hopper/pkg/domain"
)

// Verify at compile time that a Broker is a service the application can run.
var _ domain.Service = (*Broker)(nil)

// Broker manages message queues and handles client connections. It never touches
// a transport directly: the two only exchange events through the event bus. The
// zero value is not usable; build one with NewBroker.
type Broker struct {
	logger     *slog.Logger
	serializer *serializer.Serializer // should create a domain type here
	generator  domain.Generator

	eb domain.IEventBus
	fm domain.FrameManager

	clientManager    *client.Manager
	containerManager *container.Manager

	wg sync.WaitGroup

	// mu guards cancel, written by Run and read by Stop.
	mu     sync.Mutex
	cancel context.CancelFunc
}

// Option configures a Broker during construction. It is an interface rather than
// a bare function type so that options stay comparable in tests and can grow
// behaviour later without breaking callers.
type Option interface {
	apply(b *Broker)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*Broker)

func (f optionFunc) apply(b *Broker) { f(b) }

// WithLogger sets the structured logger used by the broker. Required.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(b *Broker) {
		b.logger = logger
	})
}

// WithEventBus sets the bus the broker exchanges events with the transports on.
// Required.
func WithEventBus(eb domain.IEventBus) Option {
	return optionFunc(func(b *Broker) {
		b.eb = eb
	})
}

// WithGenerator sets the generator used to identify containers and channels.
// Required.
func WithGenerator(generator domain.Generator) Option {
	return optionFunc(func(b *Broker) {
		b.generator = generator
	})
}

// WithSerializer sets the frame serializer. Required.
func WithSerializer(s *serializer.Serializer) Option {
	return optionFunc(func(b *Broker) {
		b.serializer = s
	})
}

// WithFrameManager sets the frame classifier. Required.
func WithFrameManager(fm domain.FrameManager) Option {
	return optionFunc(func(b *Broker) {
		b.fm = fm
	})
}

// WithClientManager sets the registry of connected clients. Required.
func WithClientManager(manager *client.Manager) Option {
	return optionFunc(func(b *Broker) {
		b.clientManager = manager
	})
}

// WithContainerManager sets the registry of client containers. Required.
func WithContainerManager(manager *container.Manager) Option {
	return optionFunc(func(b *Broker) {
		b.containerManager = manager
	})
}

// NewBroker builds a Broker from opts. It returns an error when a required
// option is missing, so a caller never receives a partially initialised Broker.
func NewBroker(opts ...Option) (*Broker, error) {
	b := &Broker{}
	for _, opt := range opts {
		opt.apply(b)
	}

	switch {
	case b.logger == nil:
		return nil, errors.New("broker: logger is required")
	case b.eb == nil:
		return nil, errors.New("broker: event bus is required")
	case b.generator == nil:
		return nil, errors.New("broker: generator is required")
	case b.serializer == nil:
		return nil, errors.New("broker: serializer is required")
	case b.fm == nil:
		return nil, errors.New("broker: frame manager is required")
	case b.clientManager == nil:
		return nil, errors.New("broker: client manager is required")
	case b.containerManager == nil:
		return nil, errors.New("broker: container manager is required")
	}

	return b, nil
}

// Run subscribes the broker to the event bus and returns once it is listening.
func (b *Broker) Run(ctx context.Context) error {
	b.logger.InfoContext(ctx, "starting broker")

	ctx, cancel := context.WithCancel(ctx)

	b.mu.Lock()
	b.cancel = cancel
	b.mu.Unlock()

	rcvdFrameCh := b.eb.Subscribe(string(domain.EventTypeReceiveMessage))
	newConnCh := b.eb.Subscribe(string(domain.EventTypeNewConnection))
	closedConnCh := b.eb.Subscribe(string(domain.EventTypeConnectionClosed))

	b.wg.Go(func() { b.onReceivingMessage(ctx, rcvdFrameCh) })
	b.wg.Go(func() { b.onNewClientConnection(ctx, newConnCh) })
	b.wg.Go(func() { b.onClientDisconnect(ctx, closedConnCh) })

	return nil
}

// Stop disconnects every client and waits for the event handlers to return.
func (b *Broker) Stop(ctx context.Context) error {
	b.logger.InfoContext(ctx, "stopping broker")

	b.mu.Lock()
	cancel := b.cancel
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	err := b.clientManager.Shutdown(ctx)

	b.wg.Wait()

	if err != nil {
		return fmt.Errorf("shutdown client manager: %w", err)
	}

	return nil
}

// Name returns the service name.
func (b *Broker) Name() string {
	return "hopper-broker"
}
