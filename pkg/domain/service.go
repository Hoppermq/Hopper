package domain

import "context"

// Service represent the contract for the Service that can be used by the application
// or as subservice by the broker.
// Implementations must be safe to Stop even if Run failed or was never called.
type Service interface {
	// Name identifies the service in logs.
	Name() string

	// Run starts the service. It should return once the service is running or
	// has failed to start, not block for the service's lifetime.
	Run(ctx context.Context) error

	// Stop shuts the service down, respecting ctx's deadline.
	Stop(ctx context.Context) error
}
