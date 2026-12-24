package client_test

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/hoppermq/hopper/pkg/client"
	"github.com/hoppermq/hopper/pkg/domain/mocks"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var errDial = errors.New("dial refused")

func TestNewClient(t *testing.T) {
	t.Parallel()

	_, err := client.NewClient()
	require.EqualError(t, err, "client: logger is required")

	c, err := client.NewClient(client.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	require.NotNil(t, c)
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
