package handlers

import (
	"net/http"
	"strings"

	"spearhook/platform"

	"github.com/gin-gonic/gin"
)

// GetEnvironmentCheck returns optional Docker daemon readiness (built-in Go runtime needs no external dependency).
func GetEnvironmentCheck(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	refresh := c.Query("refresh") == "1" || strings.EqualFold(c.Query("refresh"), "true")

	report := platform.CheckRuntimeEnvironment(c.Request.Context(), platform.RuntimeEnvOptions{
		Refresh:          refresh,
		IncludeSensitive: user.Role.IsAdmin(),
	})
	c.JSON(http.StatusOK, report)
}
