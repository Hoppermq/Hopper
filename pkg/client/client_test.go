package client_test

import (
	"errors"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/hoppermq/hopper/pkg/client"
	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/hoppermq/hopper/pkg/domain/mocks"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var errDial = errors.New("dial refused")

func TestNewClient(t *testing.T) {
	t.Parallel()

	_, err := client.NewClient()
	require.EqualError(t, err, "client: logger is required")

	logger := client.WithLogger(slog.New(slog.DiscardHandler))

	_, err = client.NewClient(logger)
	require.EqualError(t, err, "client: config is required when no transport is set")

	_, err = client.NewClient(logger, client.WithConfig(&config.ClientConfiguration{}))
	require.EqualError(t, err, "client: tcp client: transport.host is required")
}

func TestClient_DialsTheConfiguredAddress(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { require.NoError(t, listener.Close()) }()

	accepted := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			acceptErr = conn.Close()
		}
		accepted <- acceptErr
	}()

	addr, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)

	c, err := client.NewClient(
		client.WithLogger(slog.New(slog.DiscardHandler)),
		client.WithConfig(&config.ClientConfiguration{Transport: config.TransportConfig{
			Host:                "127.0.0.1",
			Port:                addr.Port,
			ReconnectInterval:   10 * time.Millisecond,
			HealthCheckInterval: time.Minute,
			CircuitFailures:     5,
			CircuitTimeout:      time.Minute,
		}}),
	)
	require.NoError(t, err)

	require.NoError(t, c.Run(t.Context()))

	select {
	case err = <-accepted:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the client did not dial the configured address")
	}

	require.NoError(t, c.Stop(t.Context()))
}

func TestClient_StopStopsTheTransport(t *testing.T) {
	t.Parallel()

	transport := mocks.NewMockTransport(t)
	transport.EXPECT().Name().Return("transport").Maybe()
	transport.EXPECT().Run(mock.Anything).Return(nil).Once()
	transport.EXPECT().Stop(mock.Anything).Return(errDial).Once()

	c, err := client.NewClient(
		client.WithLogger(slog.New(slog.DiscardHandler)),
		client.WithTransport(transport),
	)
	require.NoError(t, err)
	require.NoError(t, c.Run(t.Context()))
	require.ErrorIs(t, c.Stop(t.Context()), errDial)
}

func TestClient_UsesTheInjectedTransport(t *testing.T) {
	t.Parallel()

	transport := mocks.NewMockTransport(t)
	transport.EXPECT().Name().Return("transport").Maybe()
	transport.EXPECT().Run(mock.Anything).Return(errDial).Once()

	c, err := client.NewClient(
		client.WithLogger(slog.New(slog.DiscardHandler)),
		client.WithTransport(transport),
	)
	require.NoError(t, err)
	require.ErrorIs(t, c.Run(t.Context()), errDial)
}
