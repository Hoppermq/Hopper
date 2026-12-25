package tcp_test

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/hoppermq/hopper/pkg/client/transport/tcp"
	"github.com/stretchr/testify/require"
)

// newClient returns a transport pointed at a fresh local listener.
func newClient(t *testing.T) (*tcp.Client, net.Listener) {
	t.Helper()

	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	addr, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)

	c, err := tcp.NewTCPClient(
		tcp.WithLogger(slog.New(slog.DiscardHandler)),
		tcp.WithConfig(&config.TransportConfig{
			Host:                "127.0.0.1",
			Port:                addr.Port,
			ReconnectInterval:   10 * time.Millisecond,
			HealthCheckInterval: 20 * time.Millisecond,
			CircuitFailures:     5,
			CircuitTimeout:      time.Minute,
		}),
	)
	require.NoError(t, err)

	return c, listener
}

func TestClient_RunReturnsOnceConnected(t *testing.T) {
	t.Parallel()

	c, _ := newClient(t)

	start := time.Now()
	require.NoError(t, c.Run(t.Context()))
	require.Less(t, time.Since(start), 5*time.Second)
	require.True(t, c.IsHealthy())

	// The broker is silent, so the client is blocked reading.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, c.Stop(ctx))
	require.False(t, c.IsHealthy())
}

func TestClient_KeepsAnIdleConnection(t *testing.T) {
	t.Parallel()

	c, _ := newClient(t)
	require.NoError(t, c.Run(t.Context()))

	// The health check used to put a one second deadline on the connection.
	time.Sleep(1500 * time.Millisecond)

	require.True(t, c.IsHealthy())
	require.EqualValues(t, 1, c.GetHealthMetrics()["total_connections"])
	require.NoError(t, c.Stop(t.Context()))
}

func TestClient_ReconnectsWhenTheConnectionIsLost(t *testing.T) {
	t.Parallel()

	c, listener := newClient(t)
	require.NoError(t, c.Run(t.Context()))

	conn, err := listener.Accept()
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	require.Eventually(t, func() bool {
		return c.IsHealthy() && c.GetHealthMetrics()["total_connections"] == int64(2)
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, c.Stop(t.Context()))
}

func TestClient_StopWithoutRun(t *testing.T) {
	t.Parallel()

	c, _ := newClient(t)
	require.NoError(t, c.Stop(t.Context()))
}
