// Package routes holds the route table of the HTTP API.
package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// BaseRoutes returns a registration that mounts the routes under "/". Pass the
// result to http.WithRoutes.
func BaseRoutes() func(router gin.IRouter) {
	return func(router gin.IRouter) {
		router.GET("/", func(ctx *gin.Context) {
			ctx.JSON(http.StatusOK, "hello world")
		})
	}
}
