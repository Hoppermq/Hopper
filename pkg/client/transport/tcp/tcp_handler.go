// Package tcp provides the TCP transport of the client SDK.
package tcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/hoppermq/hopper/pkg/domain"
)

// HealthStatus is the state of the connection to the broker.
type HealthStatus int32

// Connection states.
const (
	StatusDisconnected HealthStatus = iota
	StatusConnecting
	StatusConnected
	StatusDegraded
	StatusFailed
)

// CircuitState is the state of the reconnection circuit breaker.
type CircuitState int32

// Circuit breaker states.
const (
	CircuitClosed CircuitState = iota
	CircuitOpen
	CircuitHalfOpen
)

// Client provides a production-grade TCP client service with health monitoring and
// auto-reconnection.
type Client struct {
	conn net.Conn
	// connMu guards conn, cancel, health.lastConnected and health.lastError.
	connMu sync.RWMutex

	logger *slog.Logger
	config *config.TransportConfig

	health struct {
		status            int32
		lastConnected     time.Time
		lastError         error
		consecutiveErrors int32
		totalConnections  int64
		totalErrors       int64
	}

	circuit struct {
		state       int32
		failures    int32
		lastFailure time.Time
		nextRetry   time.Time
	}

	cancel context.CancelFunc

	// connected is closed once the first connection is established.
	connected     chan struct{}
	connectedOnce sync.Once

	wg sync.WaitGroup
}

const (
	// _firstConnectionTimeout bounds how long Run waits for the broker.
	_firstConnectionTimeout = 10 * time.Second
	_dialTimeout            = 5 * time.Second
	// _keepAliveProbes is how many unanswered probes mark a connection as dead.
	_keepAliveProbes = 3
)

// Verify at compile time that a Client is a transport the SDK can run.
var _ domain.Transport = (*Client)(nil)

// Option configures a Client during construction. It is an interface rather than
// a bare function type so that options stay comparable in tests and can grow
// behaviour later without breaking callers.
type Option interface {
	apply(c *Client)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*Client)

func (f optionFunc) apply(c *Client) { f(c) }

// WithLogger sets the logger for the TCP client.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(c *Client) {
		c.logger = logger
	})
}

// WithConfig sets the transport section of the client configuration. It is
// required: the transport has no default of its own.
func WithConfig(cfg *config.TransportConfig) Option {
	return optionFunc(func(c *Client) {
		c.config = cfg
	})
}

// NewTCPClient builds the TCP transport of the SDK from opts. It returns an error
// when a required option is missing or the configuration is invalid.
func NewTCPClient(opts ...Option) (*Client, error) {
	t := &Client{connected: make(chan struct{})}

	atomic.StoreInt32(&t.health.status, int32(StatusDisconnected))
	atomic.StoreInt32(&t.circuit.state, int32(CircuitClosed))

	for _, opt := range opts {
		opt.apply(t)
	}

	if t.logger == nil {
		return nil, errors.New("tcp client: logger is required")
	}
	if t.config == nil {
		return nil, errors.New("tcp client: config is required")
	}
	if err := t.config.Validate(); err != nil {
		return nil, fmt.Errorf("tcp client: %w", err)
	}

	return t, nil
}

// Run connects in the background and returns once the first connection is
// established. It gives up, and stops retrying, when that takes too long.
func (t *Client) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)

	t.connMu.Lock()
	t.cancel = cancel
	t.connMu.Unlock()

	t.wg.Go(func() {
		if err := t.HandleConnection(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.logger.WarnContext(ctx, "tcp client stopped connecting", "error", err)
		}
	})

	timeout := time.NewTimer(_firstConnectionTimeout)
	defer timeout.Stop()

	select {
	case <-t.connected:
		return nil
	case <-ctx.Done():
		cancel()
		return fmt.Errorf("tcp client stopped: %w", ctx.Err())
	case <-timeout.C:
		cancel()
		t.wg.Wait()

		return fmt.Errorf("connect to %s: %w", t.address(), t.lastError())
	}
}

// Stop closes the connection and waits for the background work to end, honouring
// ctx's deadline.
func (t *Client) Stop(ctx context.Context) error {
	t.connMu.RLock()
	cancel := t.cancel
	t.connMu.RUnlock()

	if cancel != nil {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("tcp client stopped: %w", ctx.Err())
	}
}

// HandleConnection connects, reads until the connection is lost and reconnects,
// until ctx ends.
func (t *Client) HandleConnection(ctx context.Context) error {
	for {
		if t.shouldAttemptConnection() {
			if conn := t.connect(ctx); conn != nil {
				t.readMessages(ctx, conn)
			}
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("tcp client stopped: %w", ctx.Err())
		case <-time.After(t.config.ReconnectInterval):
		}
	}
}

// Name returns the service name.
func (t *Client) Name() string {
	return "tcp_transport_service"
}

// IsHealthy returns true if the client is in a healthy state.
func (t *Client) IsHealthy() bool {
	status := HealthStatus(atomic.LoadInt32(&t.health.status))
	return status == StatusConnected
}

// IsDegraded returns true if the client is degraded but operational.
func (t *Client) IsDegraded() bool {
	status := HealthStatus(atomic.LoadInt32(&t.health.status))
	return status == StatusDegraded
}

// GetHealthStatus returns the current health status.
func (t *Client) GetHealthStatus() HealthStatus {
	return HealthStatus(atomic.LoadInt32(&t.health.status))
}

// GetHealthMetrics returns health metrics.
func (t *Client) GetHealthMetrics() map[string]any {
	t.connMu.RLock()
	defer t.connMu.RUnlock()

	return map[string]any{
		"status":             t.GetHealthStatus(),
		"last_connected":     t.health.lastConnected,
		"consecutive_errors": atomic.LoadInt32(&t.health.consecutiveErrors),
		"total_connections":  atomic.LoadInt64(&t.health.totalConnections),
		"total_errors":       atomic.LoadInt64(&t.health.totalErrors),
		"circuit_state":      CircuitState(atomic.LoadInt32(&t.circuit.state)),
		"circuit_failures":   atomic.LoadInt32(&t.circuit.failures),
	}
}

// HandleConnectionError drops the connection and records the failure.
func (t *Client) HandleConnectionError(ctx context.Context, err error) {
	t.closeConnection()

	consecutive := atomic.AddInt32(&t.health.consecutiveErrors, 1)
	atomic.AddInt64(&t.health.totalErrors, 1)

	t.connMu.Lock()
	t.health.lastError = err
	t.connMu.Unlock()

	t.recordCircuitFailure(ctx)

	if consecutive < 3 {
		t.setHealthStatus(StatusDegraded)
	} else {
		t.setHealthStatus(StatusFailed)
	}

	t.logger.WarnContext(ctx, "connection error",
		"error", err,
		"consecutive_errors", consecutive,
		"circuit_state", CircuitState(atomic.LoadInt32(&t.circuit.state)))
}

// connect dials the broker once. It returns nil when that fails.
func (t *Client) connect(ctx context.Context) net.Conn {
	t.setHealthStatus(StatusConnecting)

	dialer := net.Dialer{
		Timeout: _dialTimeout,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     t.config.HealthCheckInterval,
			Interval: t.config.HealthCheckInterval,
			Count:    _keepAliveProbes,
		},
	}

	conn, err := dialer.DialContext(ctx, "tcp", t.address())
	if err != nil {
		if ctx.Err() == nil {
			t.HandleConnectionError(ctx, err)
		}
		return nil
	}

	t.setConnection(conn)
	t.setHealthStatus(StatusConnected)
	t.resetCircuit()
	atomic.AddInt64(&t.health.totalConnections, 1)
	t.connectedOnce.Do(func() { close(t.connected) })

	t.logger.InfoContext(ctx, "connected successfully", "address", t.address())

	return conn
}

// readMessages reads from conn until it is lost or ctx ends. An idle connection is
// not an error, so reads have no deadline: closing conn is what ends them.
func (t *Client) readMessages(ctx context.Context, conn net.Conn) {
	stopClosing := context.AfterFunc(ctx, t.closeConnection)
	defer stopClosing()

	buffer := make([]byte, 4096)

	for {
		n, err := conn.Read(buffer)
		if n > 0 {
			t.resetConsecutiveErrors()
			t.logger.InfoContext(ctx, "received", "bytes", n, "data", string(buffer[:n]))
		}

		if err != nil {
			if ctx.Err() != nil {
				// The AfterFunc may still be running: Stop must find it done.
				t.closeConnection()
				return
			}

			t.HandleConnectionError(ctx, err)
			return
		}
	}
}

func (t *Client) address() string {
	return net.JoinHostPort(t.config.Host, strconv.Itoa(t.config.Port))
}

func (t *Client) lastError() error {
	t.connMu.RLock()
	defer t.connMu.RUnlock()

	if t.health.lastError == nil {
		return errors.New("no answer from the broker")
	}

	return t.health.lastError
}

func (t *Client) shouldAttemptConnection() bool {
	circuitState := CircuitState(atomic.LoadInt32(&t.circuit.state))

	switch circuitState {
	case CircuitOpen:
		return time.Now().After(t.circuit.nextRetry)
	case CircuitHalfOpen:
		return true
	default:
		return true
	}
}

func (t *Client) recordCircuitFailure(ctx context.Context) {
	failures := atomic.AddInt32(&t.circuit.failures, 1)
	t.circuit.lastFailure = time.Now()

	if int(failures) >= t.config.CircuitFailures {
		atomic.StoreInt32(&t.circuit.state, int32(CircuitOpen))
		t.circuit.nextRetry = time.Now().Add(t.config.CircuitTimeout)
		t.logger.WarnContext(ctx, "circuit breaker opened", "failures", failures)
	}
}

func (t *Client) resetCircuit() {
	atomic.StoreInt32(&t.circuit.state, int32(CircuitClosed))
	atomic.StoreInt32(&t.circuit.failures, 0)
}

func (t *Client) resetConsecutiveErrors() {
	atomic.StoreInt32(&t.health.consecutiveErrors, 0)
}

func (t *Client) setHealthStatus(status HealthStatus) {
	atomic.StoreInt32(&t.health.status, int32(status))
}

func (t *Client) setConnection(conn net.Conn) {
	t.connMu.Lock()
	defer t.connMu.Unlock()

	if t.conn != nil {
		// The connection is discarded either way.
		_ = t.conn.Close()
	}
	t.conn = conn
	t.health.lastConnected = time.Now()
}

func (t *Client) closeConnection() {
	t.connMu.Lock()
	defer t.connMu.Unlock()

	if t.conn != nil {
		// The connection is discarded either way.
		_ = t.conn.Close()
		t.conn = nil
	}
	t.setHealthStatus(StatusDisconnected)
}
