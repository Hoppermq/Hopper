package core

import (
	"bytes"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/hoppermq/hopper/internal/common"
	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/internal/mq/core/client"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/container"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/frames"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/serializer"
	"github.com/hoppermq/hopper/pkg/domain"
	"github.com/stretchr/testify/require"
)

func newEventBus(t *testing.T) *events.EventBus {
	t.Helper()

	eb, err := events.NewEventBus(events.WithConfig(&events.Config{}))
	require.NoError(t, err)

	return eb
}

func brokerOptions(eb domain.IEventBus) []Option {
	pool := common.NewPool(func() *bytes.Buffer { return &bytes.Buffer{} })

	return []Option{
		WithLogger(slog.New(slog.DiscardHandler)),
		WithEventBus(eb),
		WithGenerator(common.GenerateIdentifier),
		WithSerializer(serializer.NewSerializer(pool)),
		WithFrameManager(&frames.FrameManager{}),
		WithClientManager(client.NewManager(common.GenerateIdentifier)),
		WithContainerManager(container.NewContainerManager()),
	}
}

func TestNewBroker_RequiresEveryDependency(t *testing.T) {
	t.Parallel()

	opts := brokerOptions(newEventBus(t))
	missing := []string{
		"logger", "event bus", "generator", "serializer",
		"frame manager", "client manager", "container manager",
	}
	require.Len(t, opts, len(missing))

	// opts[:i] supplies every dependency before the i-th, so that one is the
	// first the constructor misses.
	for i, name := range missing {
		b, err := NewBroker(opts[:i]...)
		require.EqualError(t, err, "broker: "+name+" is required")
		require.Nil(t, b)
	}

	b, err := NewBroker(opts...)
	require.NoError(t, err)
	require.Equal(t, "hopper-broker", b.Name())
}

func TestBroker_AnswersANewConnectionWithAnOpenFrame(t *testing.T) {
	t.Parallel()

	eb := newEventBus(t)
	b, err := NewBroker(brokerOptions(eb)...)
	require.NoError(t, err)

	sent := eb.Subscribe(string(domain.EventTypeSendMessage))

	require.NoError(t, b.Run(t.Context()))

	conn, peer := net.Pipe()
	defer peer.Close()

	require.NoError(t, eb.Publish(t.Context(), &events.NewConnectionEvent{
		Conn:      conn,
		Transport: domain.TransportTypeTCP,
		BaseEvent: events.BaseEvent{EventType: domain.EventTypeNewConnection},
	}))

	select {
	case evt := <-sent:
		msg, ok := evt.(*events.SendMessageEvent)
		require.True(t, ok)
		require.Equal(t, conn, msg.Conn)
		require.NotEmpty(t, msg.Message)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the open frame")
	}

	require.NoError(t, b.Stop(t.Context()))

	_, err = peer.Read(make([]byte, 1))
	require.Error(t, err, "Stop must close the client connection")
}

func TestBroker_StopWithoutRun(t *testing.T) {
	t.Parallel()

	b, err := NewBroker(brokerOptions(newEventBus(t))...)
	require.NoError(t, err)
	require.NoError(t, b.Stop(t.Context()))
}
