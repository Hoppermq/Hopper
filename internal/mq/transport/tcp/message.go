package tcp

import (
	"context"
	"time"

	"github.com/hoppermq/hopper/pkg/domain"
)

func (t *TCP) sendMessage(ctx context.Context, d []byte, conn domain.Connection) {
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.logger.WarnContext(ctx, "failed to set write deadline", "error", err)
	}

	_, err := conn.Write(d)
	if err != nil {
		t.logger.WarnContext(ctx, "error sending message", "error", err)
		return
	}
	t.logger.InfoContext(ctx, "message has been delivered")
}
