package core

import (
	"context"

	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/pkg/domain"
)

func (b *Broker) onNewClientConnection(ctx context.Context, ch <-chan domain.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			if c, ok := evt.(*events.NewConnectionEvent); ok {
				b.handleNewClientConnection(ctx, c)
			}
		}
	}
}

func (b *Broker) onClientDisconnect(ctx context.Context, ch <-chan domain.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			switch c := evt.(type) {
			case *events.ClientDisconnectEvent:
				b.handleConnectionClosed(ctx, c)
			case *events.ClientDisconnectedEvent:
				b.handleConnectionClosedByConn(ctx, c)
			}
		}
	}
}

func (b *Broker) onReceivingMessage(ctx context.Context, ch <-chan domain.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			if c, ok := evt.(*events.MessageReceivedEvent); ok {
				frame, err := b.serializer.DeserializeFrame(c.Message)
				if err != nil {
					b.logger.WarnContext(ctx, "failed to deserialize the frame", "error", err)
					continue
				}

				b.logger.InfoContext(ctx, "new frame received", "frame_type", frame.GetType())
				frameType := frame.GetType()
				switch {
				case b.fm.IsMessageFrame(frameType):
					b.logger.InfoContext(ctx, "message frame received", "frame_type", frameType)
				case b.fm.IsControlFrame(frameType):
					b.logger.InfoContext(ctx, "control frame received", "frame_type", frameType)
					b.RouteControlFrames(ctx, frame)
				case b.fm.IsErrorFrame(frameType):
					b.logger.InfoContext(ctx, "error frame received", "frame_type", frameType)
				}
			}
		}
	}
}
