package http

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	ginihttp "github.com/zixyos/giniservice/http"
)

func TestNewServer_RequiredOptions(t *testing.T) {
	t.Parallel()

	logger := WithLogger(slog.New(slog.DiscardHandler))

	_, err := NewServer()
	require.EqualError(t, err, "http server: logger is required")

	_, err = NewServer(logger)
	require.EqualError(t, err, "http server: config is required")
}

func TestServer_MountsRoutesAndRunsStopHooks(t *testing.T) {
	t.Parallel()

	var stopped bool

	s, err := NewServer(
		WithLogger(slog.New(slog.DiscardHandler)),
		WithConfig(&ginihttp.Config{ServiceName: "test"}),
		WithRoutes(func(router gin.IRouter) {
			router.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })
		}),
		WithOnStop(func() { stopped = true }),
	)
	require.NoError(t, err)
	require.Equal(t, "test", s.Name())

	rec := httptest.NewRecorder()
	s.srv.Engine().ServeHTTP(rec, httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/ping", http.NoBody,
	))
	require.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, s.Stop(t.Context()))
	require.True(t, stopped)
}
