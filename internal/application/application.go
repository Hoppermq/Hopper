// Package application holds the root service: the orchestrator that owns every
// long-running component (broker, HTTP servers) and drives their startup and
// graceful shutdown as a single unit.
package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/hoppermq/hopper/pkg/domain"
	serviceloader "github.com/zixyos/goloader/service"
)

// _defaultServiceName is the name reported by an Application.
const _defaultServiceName = "hopper-application"

// Verify at compile time that an Application is a service the loader can drive.
var _ serviceloader.Service = (*Application)(nil)

// Application runs every registered service in its own goroutine and
// coordinates their shutdown. The zero value is not usable; build one with New.
type Application struct {
	logger   *slog.Logger
	services []domain.Service

	// mu guards serviceID and cancel. Both are written from the goroutine
	// that boots the application and read from the one that stops it.
	mu        sync.RWMutex
	serviceID domain.ID
	cancel    context.CancelCauseFunc

	wg sync.WaitGroup
}

// Option configures an Application during construction. It is an interface
// rather than a bare function type so that options stay comparable in tests and
// can grow behaviour later without breaking callers.
type Option interface {
	apply(a *Application)
}

// optionFunc adapts a plain function to the Option interface.
type optionFunc func(*Application)

func (f optionFunc) apply(a *Application) { f(a) }

// WithLogger sets the structured logger used by the application. It is
// required: New fails when no logger is provided.
func WithLogger(logger *slog.Logger) Option {
	return optionFunc(func(a *Application) {
		a.logger = logger
	})
}

// WithService registers services to be run by the application. It can be passed
// more than once; services accumulate.
func WithService(services ...domain.Service) Option {
	return optionFunc(func(a *Application) {
		a.services = append(a.services, services...)
	})
}

// New builds an Application from opts. It returns an error when a required
// option is missing, so a caller never receives a partially initialised
// Application.
func New(opts ...Option) (*Application, error) {
	a := &Application{}
	for _, opt := range opts {
		opt.apply(a)
	}

	if a.logger == nil {
		return nil, errors.New("application: logger is required")
	}

	return a, nil
}

// Run starts every registered service in its own goroutine and blocks until ctx
// is cancelled, Stop is called, or a service fails to start. In the last case it
// returns that service's error, so the loader shuts the process down rather than
// leaving it up without its broker.
func (a *Application) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()

	a.logger.InfoContext(ctx, "starting application",
		"name", a.Name(),
		"identifier", a.id(),
	)

	for _, service := range a.services {
		a.wg.Go(func() {
			a.logger.InfoContext(ctx, "starting service", "name", service.Name())

			if err := service.Run(ctx); err != nil {
				cancel(fmt.Errorf("run %s: %w", service.Name(), err))
			}
		})
	}

	<-ctx.Done()

	if cause := context.Cause(ctx); !errors.Is(cause, ctx.Err()) {
		//nolint:wrapcheck // It is the error a service failed with, wrapped above.
		return cause
	}

	return nil
}

// Stop gracefully shuts the application down: it cancels the context shared by
// every service, stops each one in turn, then waits for their goroutines to
// return. Failures are collected so one broken service cannot prevent the others
// from stopping.
func (a *Application) Stop(ctx context.Context) error {
	a.logger.InfoContext(ctx, "stopping application",
		"name", a.Name(),
		"identifier", a.id(),
	)

	a.mu.RLock()
	cancel := a.cancel
	a.mu.RUnlock()

	if cancel != nil {
		cancel(nil)
	}

	var errs []error

	for _, service := range a.services {
		if err := service.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", service.Name(), err))
		}
	}

	a.wg.Wait()

	return errors.Join(errs...)
}

// SetServiceID records the identifier assigned to the application by the service
// loader. It is safe to call concurrently with Run and Stop.
func (a *Application) SetServiceID(serviceID serviceloader.UUID) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.serviceID = domain.ID(uuid.UUID(serviceID).String())
}

// Name returns the service name.
func (a *Application) Name() string {
	return _defaultServiceName
}

func (a *Application) id() domain.ID {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.serviceID
}
