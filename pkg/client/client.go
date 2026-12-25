// Package client represent the hoppermq client.
package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/hoppermq/hopper/pkg/client/transport/tcp"
	"github.com/hoppermq/hopper/pkg/domain"
)

// ClientState tells whether the client is running.
type ClientState bool

// Client represent the sdk client.
type Client struct {
	id    domain.ID
	state ClientState

	conn      domain.Connection
	transport domain.Transport

	subscriptions     map[string]string
	subscriptionsByID map[domain.ID]string

	inboundQueue  chan string
	outboundQueue chan string

	mu     sync.RWMutex
	wg     sync.WaitGroup
	cancel context.CancelFunc

	config *config.ClientConfiguration
	logger *slog.Logger
}

// Option configures a Client during construction. It is an interface rather than
// a bare function type so that options stay comparable in tests and can grow
// behaviour later without breaking callers.
type Option interface {
	apply(c *Client)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*Client)

func (f optionFunc) apply(c *Client) { f(c) }

// WithConfig sets the client configuration. Its transport section is handed to the
// TCP transport, so it is required unless WithTransport is used.
func WithConfig(cfg *config.ClientConfiguration) Option {
	return optionFunc(func(c *Client) {
		c.config = cfg
	})
}

// WithLogger sets the structured logger used by the client. It is required:
// NewClient fails when no logger is provided.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(c *Client) {
		c.logger = logger
	})
}

// WithTransport sets the transport used to reach the broker. It is optional: a
// TCP transport built from the client configuration is used when it is not set.
func WithTransport(transport domain.Transport) Option {
	return optionFunc(func(c *Client) {
		c.transport = transport
	})
}

// NewClient builds a Client from opts. It returns an error when a required
// option is missing.
func NewClient(opts ...Option) (*Client, error) {
	c := &Client{}
	for _, opt := range opts {
		opt.apply(c)
	}

	if c.logger == nil {
		return nil, errors.New("client: logger is required")
	}

	if c.transport == nil {
		if c.config == nil {
			return nil, errors.New("client: config is required when no transport is set")
		}

		transport, err := tcp.NewTCPClient(
			tcp.WithLogger(c.logger),
			tcp.WithConfig(&c.config.Transport),
		)
		if err != nil {
			return nil, fmt.Errorf("client: %w", err)
		}
		c.transport = transport
	}

	return c, nil
}

// Run start the client sdk workers.
func (c *Client) Run(ctx context.Context) error {
	c.logger.InfoContext(ctx, "starting hopperMQ client")
	ctx, c.cancel = context.WithCancel(ctx)

	c.setState(true)
	if err := c.transport.Run(ctx); err != nil {
		return fmt.Errorf("run %s: %w", c.transport.Name(), err)
	}

	<-ctx.Done()
	return nil
}

// Stop gracefully shutdown the client sdk.
func (c *Client) Stop(ctx context.Context) error {
	c.logger.InfoContext(ctx, "stopping hopperMQ client", "client_id", c.id)
	c.setState(false)

	if c.cancel != nil {
		c.cancel()
	}

	if c.conn != nil {
		if err := c.conn.Close(); err != nil {
			panic(err)
		}
	}

	c.wg.Wait()
	c.logger.InfoContext(ctx, "hopperMQ client stopped successfully")
	return nil
}

func (c *Client) setState(state ClientState) {
	c.state = state
}
