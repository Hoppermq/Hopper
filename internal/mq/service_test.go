package mq

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/hoppermq/hopper/pkg/domain/mocks"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)

	tests := []struct {
		name    string
		opts    []Option
		wantErr string
	}{
		{
			name:    "error - no options",
			wantErr: "mq service: logger is required",
		},
		{
			name:    "error - logger only",
			opts:    []Option{WithLogger(logger)},
			wantErr: "mq service: broker is required",
		},
		{
			name:    "error - no transport",
			opts:    []Option{WithLogger(logger), WithBroker(mocks.NewMockService(t))},
			wantErr: "mq service: transport is required",
		},
		{
			name: "success - every required option supplied",
			opts: []Option{
				WithLogger(logger),
				WithBroker(mocks.NewMockService(t)),
				WithTransport(mocks.NewMockTransport(t)),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := New(tt.opts...)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.Nil(t, got)

				return
			}

			require.NoError(t, err)
			require.Equal(t, "hopper-mq", got.Name())
		})
	}
}

func newService(t *testing.T) (*HopperMQService, *mocks.MockService, *mocks.MockTransport) {
	t.Helper()

	broker := mocks.NewMockService(t)
	broker.EXPECT().Name().Return("broker").Maybe()

	transport := mocks.NewMockTransport(t)
	transport.EXPECT().Name().Return("transport").Maybe()

	service, err := New(
		WithLogger(slog.New(slog.DiscardHandler)),
		WithBroker(broker),
		WithTransport(transport),
	)
	require.NoError(t, err)

	return service, broker, transport
}

func TestHopperMQService_Run(t *testing.T) {
	t.Parallel()

	t.Run("success - the broker runs before the transport", func(t *testing.T) {
		t.Parallel()

		service, broker, transport := newService(t)

		brokerRun := broker.EXPECT().Run(mock.Anything).Return(nil).Once()
		transport.EXPECT().Run(mock.Anything).Return(nil).Once().NotBefore(brokerRun)

		require.NoError(t, service.Run(t.Context()))
	})

	t.Run("error - the transport does not run without a broker", func(t *testing.T) {
		t.Parallel()

		errRun := errors.New("broker failed")
		service, broker, _ := newService(t)
		broker.EXPECT().Run(mock.Anything).Return(errRun).Once()

		require.ErrorIs(t, service.Run(t.Context()), errRun)
	})

	t.Run("error - the transport failure is returned", func(t *testing.T) {
		t.Parallel()

		errRun := errors.New("port taken")
		service, broker, transport := newService(t)
		broker.EXPECT().Run(mock.Anything).Return(nil).Once()
		transport.EXPECT().Run(mock.Anything).Return(errRun).Once()

		require.ErrorIs(t, service.Run(t.Context()), errRun)
	})
}

func TestHopperMQService_Stop(t *testing.T) {
	t.Parallel()

	errTransport := errors.New("transport stop failed")
	errBroker := errors.New("broker stop failed")

	service, broker, transport := newService(t)
	transportStop := transport.EXPECT().Stop(mock.Anything).Return(errTransport).Once()
	broker.EXPECT().Stop(mock.Anything).Return(errBroker).Once().NotBefore(transportStop)

	err := service.Stop(t.Context())
	require.ErrorIs(t, err, errTransport)
	require.ErrorIs(t, err, errBroker)
}
