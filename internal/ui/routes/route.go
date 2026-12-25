// Package routes holds the route table of the UI.
package routes

import (
	"github.com/gin-gonic/gin"
	"github.com/hoppermq/hopper/internal/ui/handlers"
)

// Routes returns a registration that mounts the UI pages, streaming pings from
// stream. Pass the result to http.WithRoutes.
func Routes(stream *handlers.PingStream) func(router gin.IRouter) {
	return func(router gin.IRouter) {
		router.GET("/", handlers.DashboardHandler())
		router.GET("/ping", stream.Ping)
		router.GET("/health", handlers.HealthHandler())
	}
}
