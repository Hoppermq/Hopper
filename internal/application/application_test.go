package application_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"

	"github.com/hoppermq/hopper/internal/application"
	"github.com/hoppermq/hopper/pkg/domain"
	"github.com/hoppermq/hopper/pkg/domain/mocks"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	serviceloader "github.com/zixyos/goloader/service"
)

func newApplication(t *testing.T, services ...domain.Service) *application.Application {
	t.Helper()

	app, err := application.New(
		application.WithLogger(slog.New(slog.DiscardHandler)),
		application.WithService(services...),
	)
	require.NoError(t, err)

	return app
}

func newMockService(t *testing.T, name string, runErr, stopErr error) *mocks.MockService {
	t.Helper()

	svc := mocks.NewMockService(t)
	svc.EXPECT().Name().Return(name).Maybe()
	svc.EXPECT().Run(mock.Anything).Return(runErr).Once()
	svc.EXPECT().Stop(mock.Anything).Return(stopErr).Once()

	return svc
}

func TestNew_RequiresALogger(t *testing.T) {
	t.Parallel()

	app, err := application.New()

	require.EqualError(t, err, "application: logger is required")
	require.Nil(t, app)
}

func TestApplication_RunStop(t *testing.T) {
	t.Parallel()

	errRun := errors.New("port taken")
	errStop := errors.New("still draining")

	tests := []struct {
		name     string
		runErrs  []error
		stopErrs []error
		wantRun  error
		wantStop error
	}{
		{
			name:     "success - every service is started and stopped",
			runErrs:  []error{nil, nil, nil},
			stopErrs: []error{nil, nil, nil},
		},
		{
			name:     "error - a service failing to start ends Run",
			runErrs:  []error{nil, errRun},
			stopErrs: []error{nil, nil},
			wantRun:  errRun,
		},
		{
			name:     "error - a service failing to stop does not spare the others",
			runErrs:  []error{nil, nil, nil},
			stopErrs: []error{nil, errStop, nil},
			wantStop: errStop,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				services := make([]domain.Service, 0, len(tt.runErrs))
				for i := range tt.runErrs {
					services = append(services,
						newMockService(t, "service", tt.runErrs[i], tt.stopErrs[i]))
				}

				app := newApplication(t, services...)

				runErr := make(chan error, 1)
				go func() { runErr <- app.Run(t.Context()) }()

				synctest.Wait()

				if tt.wantRun != nil {
					require.ErrorIs(t, <-runErr, tt.wantRun)
				} else {
					require.Empty(t, runErr, "Run must block until Stop")
				}

				require.ErrorIs(t, app.Stop(t.Context()), tt.wantStop)

				if tt.wantRun == nil {
					require.NoError(t, <-runErr, "Stop must unblock Run")
				}
			})
		})
	}
}

func TestApplication_RunCancelledByParentContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.NoError(t, newApplication(t).Run(ctx))
}

func TestApplication_StopWithoutRun(t *testing.T) {
	t.Parallel()

	app := newApplication(t)
	app.SetServiceID(serviceloader.UUID{0x01})

	require.NoError(t, app.Stop(t.Context()))
}
