package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"spearhook/config"
	"spearhook/platform/ipguard"
)

// RequireIPNotBlacklisted blocks requests whose client IP matches an enabled
// blacklist entry. Apply it to public attack-surface routes only; authenticated
// admin APIs and agent traffic must stay reachable.
func RequireIPNotBlacklisted() gin.HandlerFunc {
	return func(c *gin.Context) {
		if ipguard.IsBlacklisted(config.GetDB(), c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "IP is blacklisted"})
			return
		}
		c.Next()
	}
}
