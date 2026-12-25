package handlers

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const _pingInterval = 2 * time.Second

// PingStream serves an endless server-sent event stream to each client. Build
// one with NewPingStream, and Close it so the streams end on shutdown.
type PingStream struct {
	done  chan struct{}
	close func()
}

// NewPingStream returns a PingStream ready to serve.
func NewPingStream() *PingStream {
	done := make(chan struct{})

	return &PingStream{
		done:  done,
		close: sync.OnceFunc(func() { close(done) }),
	}
}

// Close ends every open stream. It is safe to call more than once.
func (s *PingStream) Close() { s.close() }

// Ping streams alternating ping and pong events until the client leaves or the
// stream is closed.
func (s *PingStream) Ping(ctx *gin.Context) {
	ctx.Header("Content-Type", "text/event-stream")
	ctx.Header("Cache-Control", "no-cache")
	ctx.Header("Connection", "keep-alive")
	ctx.Status(http.StatusOK)

	ticker := time.NewTicker(_pingInterval)
	defer ticker.Stop()

	messages := []string{"ping", "pong"}

	for i := 0; ; i = (i + 1) % len(messages) {
		_, err := fmt.Fprintf(ctx.Writer, "event: ping\ndata: %v\n\n", messages[i])
		if err != nil {
			return
		}

		ctx.Writer.Flush()

		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
	}
}
