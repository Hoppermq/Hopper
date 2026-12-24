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
	conn   net.Conn
	connMu sync.RWMutex

	logger *slog.Logger
	config struct {
		port         int
		address      string
		maxRetries   int
		maxRetryWait time.Duration
		retryDelay   time.Duration
		retryBackoff float64

		healthCheckInterval time.Duration
		circuitFailures     int
		circuitTimeout      time.Duration
		reconnectInterval   time.Duration
	}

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

	cancel  context.CancelFunc
	done    chan struct{}
	errChan chan error

	wg sync.WaitGroup
}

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

// WithAddress sets the target address and port.
func WithAddress(address string, port int) Option {
	return optionFunc(func(c *Client) {
		c.config.address = address
		c.config.port = port
	})
}

// WithRetryConfig sets the retry configuration.
func WithRetryConfig(
	maxRetries int,
	delay time.Duration,
	backoff float64,
	maxWait time.Duration,
) Option {
	return optionFunc(func(c *Client) {
		c.config.maxRetries = maxRetries
		c.config.retryDelay = delay
		c.config.retryBackoff = backoff
		c.config.maxRetryWait = maxWait
	})
}

// WithHealthConfig sets health monitoring configuration.
func WithHealthConfig(
	interval time.Duration,
	circuitFailures int,
	circuitTimeout time.Duration,
) Option {
	return optionFunc(func(c *Client) {
		c.config.healthCheckInterval = interval
		c.config.circuitFailures = circuitFailures
		c.config.circuitTimeout = circuitTimeout
	})
}

// NewTCPClient creates a new production-grade TCP client service.
func NewTCPClient(opts ...Option) *Client {
	t := &Client{
		done:    make(chan struct{}),
		errChan: make(chan error, 1),
		config: struct {
			port                int
			address             string
			maxRetries          int
			maxRetryWait        time.Duration
			retryDelay          time.Duration
			retryBackoff        float64
			healthCheckInterval time.Duration
			circuitFailures     int
			circuitTimeout      time.Duration
			reconnectInterval   time.Duration
		}{
			port:                5672,
			address:             "127.0.0.1",
			maxRetries:          10,
			maxRetryWait:        300 * time.Second,
			retryDelay:          1 * time.Second,
			retryBackoff:        1.5,
			healthCheckInterval: 30 * time.Second,
			circuitFailures:     5,
			circuitTimeout:      60 * time.Second,
			reconnectInterval:   5 * time.Second,
		},
	}

	atomic.StoreInt32(&t.health.status, int32(StatusDisconnected))
	atomic.StoreInt32(&t.circuit.state, int32(CircuitClosed))

	for _, opt := range opts {
		opt.apply(t)
	}

	if t.logger == nil {
		t.logger = slog.Default()
	}

	return t
}

// Run starts the connection workers and waits for the first connection.
func (t *Client) Run(ctx context.Context) error {
	ctx, t.cancel = context.WithCancel(ctx)

	t.setHealthStatus(StatusConnecting)

	t.wg.Add(3)
	go func() {
		err := t.HandleConnection(ctx)
		if err != nil {
			t.logger.WarnContext(ctx, "error handling connection", "error", err)
			<-ctx.Done()
		}
	}()
	go t.healthMonitor(ctx)
	go t.messageHandler(ctx)

	select {
	case <-ctx.Done():
		return fmt.Errorf("tcp client stopped: %w", ctx.Err())
	case err := <-t.errChan:
		return err
	case <-time.After(10 * time.Second):
		if t.IsHealthy() {
			return nil
		}
		return errors.New("failed to establish initial connection")
	}
}

// Stop gracefully shuts down the TCP client service.
func (t *Client) Stop(ctx context.Context) error {
	if t.cancel != nil {
		t.cancel()
	}

	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		t.closeConnection()
		close(t.done)
		return nil
	case <-ctx.Done():
		t.closeConnection()
		return fmt.Errorf("tcp client stopped: %w", ctx.Err())
	}
}

// HandleConnection reconnects whenever the connection is lost, until ctx ends.
func (t *Client) HandleConnection(ctx context.Context) error {
	defer t.wg.Done()

	ticker := time.NewTicker(t.config.reconnectInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("tcp client stopped: %w", ctx.Err())
		case <-ticker.C:
			if !t.isConnected() && t.shouldAttemptConnection() {
				t.attemptConnection(ctx)
			}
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

	t.health.lastError = err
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

func (t *Client) healthMonitor(ctx context.Context) {
	defer t.wg.Done()

	ticker := time.NewTicker(t.config.healthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.performHealthCheck(ctx)
		}
	}
}

func (t *Client) messageHandler(ctx context.Context) {
	defer t.wg.Done()

	buffer := make([]byte, 4096)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		conn := t.getConnection()
		if conn == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}

		if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
			t.logger.WarnContext(ctx, "error while setting read deadline", "error", err)
		}

		n, err := conn.Read(buffer)
		if err != nil {
			t.HandleConnectionError(ctx, err)
			continue
		}

		if n > 0 {
			t.resetConsecutiveErrors()
			t.logger.InfoContext(ctx, "received", "bytes", n, "data", string(buffer[:n]))
			continue
		}
	}
}

func (t *Client) attemptConnection(ctx context.Context) {
	if !t.shouldAttemptConnection() {
		return
	}

	t.setHealthStatus(StatusConnecting)

	addr := net.JoinHostPort(t.config.address, strconv.Itoa(t.config.port))

	dialer := net.Dialer{Timeout: 5 * time.Second}

	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		t.HandleConnectionError(ctx, err)
		return
	}

	t.setConnection(conn)
	t.setHealthStatus(StatusConnected)
	t.resetCircuit()

	t.health.lastConnected = time.Now()
	atomic.AddInt64(&t.health.totalConnections, 1)

	t.logger.InfoContext(ctx, "connected successfully", "address", addr)
}

func (t *Client) performHealthCheck(ctx context.Context) {
	conn := t.getConnection()
	if conn == nil {
		if t.GetHealthStatus() == StatusConnected {
			t.setHealthStatus(StatusDisconnected)
		}
		return
	}

	if err := conn.SetDeadline(time.Now().Add(1 * time.Second)); err != nil {
		t.logger.WarnContext(ctx, "failed to set health check deadline", "error", err)
	}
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

	if int(failures) >= t.config.circuitFailures {
		atomic.StoreInt32(&t.circuit.state, int32(CircuitOpen))
		t.circuit.nextRetry = time.Now().Add(t.config.circuitTimeout)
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

func (t *Client) isConnected() bool {
	t.connMu.RLock()
	defer t.connMu.RUnlock()
	return t.conn != nil
}

func (t *Client) getConnection() net.Conn {
	t.connMu.RLock()
	defer t.connMu.RUnlock()
	return t.conn
}

func (t *Client) setConnection(conn net.Conn) {
	t.connMu.Lock()
	defer t.connMu.Unlock()

	if t.conn != nil {
		// The connection is discarded either way.
		_ = t.conn.Close()
	}
	t.conn = conn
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
