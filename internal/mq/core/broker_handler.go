package core

import (
	"context"
	"fmt"

	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/container"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/frames"
	"github.com/hoppermq/hopper/pkg/domain"
)

func (b *Broker) handleNewClientConnection(ctx context.Context, evt *events.NewConnectionEvent) {
	client := b.clientManager.HandleNewClient(evt.Conn)
	ctr := b.containerManager.CreateNewContainer(
		b.generator,
		client.ID,
	)
	b.logger.InfoContext(ctx, "new container created",
		"container_id",
		ctr.GetID(),
		"current_state",
		ctr.State,
	)
	frameHeaderPayload := &frames.PayloadHeader{}
	framePayload := frames.CreateOpenFramePayload(
		frameHeaderPayload,
		client.ID,
		ctr.GetID(),
	)

	frame, err := frames.CreateFrame(
		&frames.Header{
			Size:    10,
			Type:    domain.FrameTypeOpen,
			DOFF:    domain.DOFF4,
			Channel: 0,
		},
		nil,
		framePayload,
	)
	if err != nil {
		b.logger.WarnContext(ctx, "failed to create frame from payload", "error", err)
		return
	}

	data, err := b.serializer.SerializeFrame(frame)
	if err != nil {
		b.logger.WarnContext(ctx, "failed to serialize frame", "error", err)
	}
	sendMsgEvt := &events.SendMessageEvent{
		ClientID:  client.ID,
		Conn:      client.Conn,
		Message:   data,
		Transport: domain.TransportTypeTCP,
		BaseEvent: events.BaseEvent{
			EventType: domain.EventTypeSendMessage,
		},
	}

	if err := b.eb.Publish(ctx, sendMsgEvt); err != nil {
		b.logger.WarnContext(ctx, "failed to publish new message send event", "error", err)
		return
	}

	b.containerManager.UpdateContainerState(ctr.ID, domain.ContainerOpenSent)
}

func (b *Broker) handleConnectionClosed(ctx context.Context, evt *events.ClientDisconnectEvent) {
	b.logger.InfoContext(ctx, "client disconnected event", "client", evt.ClientID)

	b.clientManager.RemoveClient(evt.ClientID)
}

func (b *Broker) handleConnectionClosedByConn(
	ctx context.Context,
	evt *events.ClientDisconnectedEvent,
) {
	client := b.clientManager.GetClientByConnection(evt.Conn)
	if client == nil {
		b.logger.WarnContext(ctx, "client not found for disconnected connection")
		return
	}

	b.logger.InfoContext(ctx, "client disconnected event", "client", client.ID)

	b.clientManager.RemoveClient(client.ID)
}

// RouteControlFrames hands a control frame to the container of its client.
func (b *Broker) RouteControlFrames(ctx context.Context, frame domain.Frame) {
	frameType := frame.GetType()

	ctr := b.getContainerForFrame(ctx, frame)
	if ctr == nil {
		b.logger.WarnContext(ctx, "container not found for frame", "frame_type", frameType)
		return
	}

	sendCallback := b.createFrameSendCallback()

	if err := ctr.HandleFrame(ctx, frame, sendCallback); err != nil {
		b.logger.ErrorContext(ctx, "failed to handle frame in container",
			"frame_type", frameType,
			"container_id", ctr.GetID(),
			"error", err)
		return
	}

	b.logger.InfoContext(ctx, "frame handled successfully",
		"frame_type", frameType,
		"container_id", ctr.GetID(),
		"container_state", ctr.GetState())
}

// RouteMessageFrames opens a channel for the message topic on every subscribed
// container.
func (b *Broker) RouteMessageFrames(ctx context.Context, frame domain.Frame) {
	framePayload, ok := frame.GetPayload().(domain.MessageFramePayload)
	if !ok {
		b.logger.WarnContext(ctx, "invalid payload type for message frame")
		return
	}

	containers := b.containerManager.FindContainersByTopic(
		framePayload.GetTopic(),
	)
	for _, ctr := range containers {
		ctr.CreateChannel(
			framePayload.GetTopic(),
			b.generator,
		)
	}
}

// RouteErrorFrames ignores error frames: handling them is not implemented yet.
func (b *Broker) RouteErrorFrames(_ domain.Frame) {}

// getContainerForFrame extracts the container from a frame based on its type and payload.
func (b *Broker) getContainerForFrame(
	ctx context.Context,
	frame domain.Frame,
) *container.Container {
	var sourceID domain.ID

	switch frame.GetType() {
	case domain.FrameTypeOpenRcvd:
		if payload, ok := frame.GetPayload().(domain.OpenRcvdFramePayload); ok {
			sourceID = payload.GetSourceID()
		}
	case domain.FrameTypeConnect:
		if payload, ok := frame.GetPayload().(domain.ConnectFramePayload); ok {
			sourceID = payload.GetSourceID()
		}
	case domain.FrameTypeSubscribe:
		if _, ok := frame.GetPayload().(domain.SubscribeFramePayload); ok {
			b.logger.WarnContext(ctx, "Subscribe frame handling not yet implemented")
			return nil
		}
	default:
		b.logger.WarnContext(ctx, "unsupported frame type for container lookup",
			"frame_type", frame.GetType(),
		)
		return nil
	}

	if sourceID == "" {
		b.logger.WarnContext(ctx, "could not extract source ID from frame",
			"frame_type", frame.GetType(),
		)
		return nil
	}

	client := b.clientManager.GetClient(sourceID)
	if client == nil {
		b.logger.WarnContext(ctx, "client not found", "source_id", sourceID)
		return nil
	}

	containerID := client.GetContainer()
	return b.containerManager.FindContainer(containerID)
}

func (b *Broker) createFrameSendCallback() func(context.Context, domain.Frame, domain.ID) error {
	return func(ctx context.Context, frame domain.Frame, clientID domain.ID) error {
		client := b.clientManager.GetClient(clientID)
		if client == nil {
			return fmt.Errorf("client not found: %s", clientID)
		}

		data, err := b.serializer.SerializeFrame(frame)
		if err != nil {
			return fmt.Errorf("failed to serialize frame: %w", err)
		}

		sendMsgEvt := &events.SendMessageEvent{
			ClientID:  clientID,
			Conn:      client.Conn,
			Message:   data,
			Transport: domain.TransportTypeTCP,
			BaseEvent: events.BaseEvent{
				EventType: domain.EventTypeSendMessage,
			},
		}

		if err := b.eb.Publish(ctx, sendMsgEvt); err != nil {
			return fmt.Errorf("failed to publish send message event: %w", err)
		}

		b.logger.InfoContext(ctx, "frame sent via callback",
			"frame_type", frame.GetType(),
			"client_id", clientID)

		return nil
	}
}
