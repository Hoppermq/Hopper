// Package mq is the message broker package.
package mq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/hoppermq/hopper/pkg/domain"
)

// Verify at compile time that the service can be run by the application.
var _ domain.Service = (*HopperMQService)(nil)

// HopperMQService runs the broker and the transport that feeds it as one
// service. The zero value is not usable; build one with New.
type HopperMQService struct {
	logger    *slog.Logger
	broker    domain.Service
	transport domain.Transport
}

// Option configures a HopperMQService during construction. It is an interface
// rather than a bare function type so that options stay comparable in tests and
// can grow behaviour later without breaking callers.
type Option interface {
	apply(s *HopperMQService)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*HopperMQService)

func (f optionFunc) apply(s *HopperMQService) { f(s) }

// WithLogger sets the structured logger used by the service. Required.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(s *HopperMQService) {
		s.logger = logger
	})
}

// WithBroker sets the broker. Required.
func WithBroker(broker domain.Service) Option {
	return optionFunc(func(s *HopperMQService) {
		s.broker = broker
	})
}

// WithTransport sets the transport clients connect through. Required.
func WithTransport(transport domain.Transport) Option {
	return optionFunc(func(s *HopperMQService) {
		s.transport = transport
	})
}

// New builds a HopperMQService from opts. It returns an error when a required
// option is missing.
func New(opts ...Option) (*HopperMQService, error) {
	s := &HopperMQService{}
	for _, opt := range opts {
		opt.apply(s)
	}

	if s.logger == nil {
		return nil, errors.New("mq service: logger is required")
	}

	if s.broker == nil {
		return nil, errors.New("mq service: broker is required")
	}

	if s.transport == nil {
		return nil, errors.New("mq service: transport is required")
	}

	return s, nil
}

// Name returns the service name.
func (h *HopperMQService) Name() string {
	return "hopper-mq" // should be loaded from config.
}

// Run starts the broker, then the transport. The order matters: the broker must
// be subscribed to the event bus before the first connection is accepted, or
// that connection's event reaches nobody.
func (h *HopperMQService) Run(ctx context.Context) error {
	if err := h.broker.Run(ctx); err != nil {
		return fmt.Errorf("run %s: %w", h.broker.Name(), err)
	}

	if err := h.transport.Run(ctx); err != nil {
		return fmt.Errorf("run %s: %w", h.transport.Name(), err)
	}

	h.logger.InfoContext(ctx, "service running", "name", h.Name())

	return nil
}

// Stop shuts the transport down, then the broker. Both are stopped even when the
// first one fails.
func (h *HopperMQService) Stop(ctx context.Context) error {
	h.logger.InfoContext(ctx, "stopping service", "name", h.Name())

	var errs []error

	if err := h.transport.Stop(ctx); err != nil {
		errs = append(errs, fmt.Errorf("stop %s: %w", h.transport.Name(), err))
	}

	if err := h.broker.Stop(ctx); err != nil {
		errs = append(errs, fmt.Errorf("stop %s: %w", h.broker.Name(), err))
	}

	return errors.Join(errs...)
}
