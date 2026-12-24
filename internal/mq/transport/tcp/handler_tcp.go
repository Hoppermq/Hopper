// Package tcp provides the TCP transport of the Hopper message queue system.
package tcp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/pkg/domain"
)

// Verify at compile time that a TCP is a transport the mq service can run.
var _ domain.Transport = (*TCP)(nil)

// Config holds the TCP transport settings.
type Config struct {
	ServiceName string `koanf:"service_name"`
	Host        string `koanf:"host"`
	Port        uint16 `koanf:"port"`
}

// TCP accepts client connections and bridges them to the event bus. The zero
// value is not usable; build one with NewTCP.
type TCP struct {
	logger *slog.Logger
	cfg    *Config
	eb     domain.IEventBus

	wg sync.WaitGroup

	// mu guards listener and cancel, written by Run and read by Stop.
	mu       sync.RWMutex
	listener net.Listener
	cancel   context.CancelFunc
}

// Option configures a TCP during construction. It is an interface rather than a
// bare function type so that options stay comparable in tests and can grow
// behaviour later without breaking callers.
type Option interface {
	apply(t *TCP)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*TCP)

func (f optionFunc) apply(t *TCP) { f(t) }

// WithLogger sets the structured logger used by the transport. Required.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(t *TCP) {
		t.logger = logger
	})
}

// WithConfig sets the transport configuration (name, listen address). Required.
func WithConfig(cfg *Config) Option {
	return optionFunc(func(t *TCP) {
		t.cfg = cfg
	})
}

// WithEventBus sets the bus connections and messages are published on. Required.
func WithEventBus(eb domain.IEventBus) Option {
	return optionFunc(func(t *TCP) {
		t.eb = eb
	})
}

// NewTCP builds a TCP from opts. It returns an error when a required option is
// missing. It performs no I/O: the port is only bound by Run.
func NewTCP(opts ...Option) (*TCP, error) {
	t := &TCP{}
	for _, opt := range opts {
		opt.apply(t)
	}

	if t.logger == nil {
		return nil, errors.New("tcp transport: logger is required")
	}

	if t.cfg == nil {
		return nil, errors.New("tcp transport: config is required")
	}

	if t.eb == nil {
		return nil, errors.New("tcp transport: event bus is required")
	}

	return t, nil
}

// HandleConnection accepts connections until the listener is closed.
func (t *TCP) HandleConnection(ctx context.Context) error {
	t.mu.RLock()
	listener := t.listener
	t.mu.RUnlock()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("transport stopped: %w", ctx.Err())
			}

			return fmt.Errorf("accept connection: %w", err)
		}

		t.wg.Go(func() { t.processConnection(ctx, conn) })
	}
}

// Run binds the configured address and starts accepting connections in the
// background. It returns an error when the address cannot be bound.
func (t *TCP) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)

	addr := net.JoinHostPort(t.cfg.Host, strconv.Itoa(int(t.cfg.Port)))

	var lc net.ListenConfig

	listener, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		cancel()

		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	t.mu.Lock()
	t.listener = listener
	t.cancel = cancel
	t.mu.Unlock()

	msgSenderCh := t.eb.Subscribe(string(domain.EventTypeSendMessage))

	t.wg.Go(func() { t.handleMessageSending(ctx, msgSenderCh) })
	t.wg.Go(func() {
		if err := t.HandleConnection(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.logger.WarnContext(ctx, "tcp transport stopped accepting", "error", err)
		}
	})

	t.logger.InfoContext(ctx, "tcp transport running", "address", listener.Addr().String())

	return nil
}

// Stop closes the listener and every open connection, then waits for their
// handlers to return, honouring ctx's deadline.
func (t *TCP) Stop(ctx context.Context) error {
	t.logger.InfoContext(ctx, "stopping tcp transport")

	t.mu.RLock()
	listener, cancel := t.listener, t.cancel
	t.mu.RUnlock()

	if cancel != nil {
		cancel()
	}

	var errs []error

	if listener != nil {
		if err := listener.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close listener: %w", err))
		}
	}

	done := make(chan struct{})

	go func() {
		t.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		errs = append(errs, fmt.Errorf("wait for connections to close: %w", ctx.Err()))
	}

	return errors.Join(errs...)
}

// Name returns the service name.
func (t *TCP) Name() string {
	return t.cfg.ServiceName
}

func (t *TCP) processConnection(ctx context.Context, conn domain.Connection) {
	defer func() {
		// The broker, or the shutdown below, may have closed it already.
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.logger.WarnContext(ctx, "failed to close connection", "error", err)
		}
	}()

	// Reads block for up to 50 seconds. Closing the connection is what lets
	// them return, and Stop finish, as soon as the transport is stopped.
	stopClosing := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClosing()

	evt := &events.NewConnectionEvent{
		Conn:      conn,
		Transport: domain.TransportTypeTCP,
		BaseEvent: events.BaseEvent{
			EventType: domain.EventTypeNewConnection,
		},
	}

	if err := t.eb.Publish(ctx, evt); err != nil {
		t.logger.WarnContext(ctx, "failed to publish new connection event", "error", err)
		return
	}

	t.logger.InfoContext(ctx, "channel event published",
		"publisher",
		t.Name(),
		"event",
		evt.GetType(),
		"transport",
		evt.GetType(),
	)

	for {
		select {
		case <-ctx.Done():
			return
		default:
			err := t.receiveMsg(ctx, conn)
			if err != nil {
				return
			}
		}
	}
}

func (t *TCP) receiveMsg(ctx context.Context, conn domain.Connection) error {
	reader := bufio.NewReader(conn)
	if err := conn.SetReadDeadline(time.Now().Add(50 * time.Second)); err != nil {
		t.logger.WarnContext(ctx, "failed to set read deadline", "error", err)
		return fmt.Errorf("set read deadline: %w", err)
	}

	msg, err := reader.ReadBytes('\n')
	if ctx.Err() != nil {
		return fmt.Errorf("transport stopped: %w", ctx.Err())
	}

	if err != nil {
		if errors.Is(err, io.EOF) {
			t.logger.InfoContext(ctx, "client disconnected from tcp")
			evt := &events.ClientDisconnectedEvent{
				Transport: domain.TransportTypeTCP,
				Conn:      conn,
				BaseEvent: events.BaseEvent{
					EventType: domain.EventTypeConnectionClosed,
				},
			}

			if pubErr := t.eb.Publish(ctx, evt); pubErr != nil {
				t.logger.WarnContext(ctx, "failed to publish client disconnected event",
					"error", pubErr,
				)
			}

			return fmt.Errorf("read message: %w", err)
		}
	}

	t.logger.InfoContext(ctx, "new message receive", "content", msg)
	evt := &events.MessageReceivedEvent{
		Message:   msg,
		Transport: domain.TransportTypeTCP,
		BaseEvent: events.BaseEvent{
			EventType: domain.EventTypeReceiveMessage,
		},
	}

	if err := t.eb.Publish(ctx, evt); err != nil {
		t.logger.WarnContext(ctx, "failed to publish message event", "error", err)
		return fmt.Errorf("publish message: %w", err)
	}

	return nil
}

func (t *TCP) handleMessageSending(ctx context.Context, ch <-chan domain.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			if c, ok := evt.(*events.SendMessageEvent); ok {
				t.logger.InfoContext(ctx, "new message event received",
					"transport", c.Transport,
					"client_id", c.ClientID,
				)
				t.sendMessage(ctx, c.Message, c.Conn)
			}
		}
	}
}
