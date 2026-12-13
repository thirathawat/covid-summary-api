package covid

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// evaluatePreconditions runs only for an existing representation. Without an
// ETag, only the wildcard can match (RFC 9110 sections 13.1.1 and 13.1.2).
func evaluatePreconditions(c *gin.Context) {
	h := c.Request.Header
	if tags := h.Values("If-Match"); len(tags) > 0 && !isWildcard(tags) {
		c.AbortWithStatus(http.StatusPreconditionFailed)
		return
	}
	if isWildcard(h.Values("If-None-Match")) {
		c.AbortWithStatus(http.StatusNotModified)
	}
}

func isWildcard(values []string) bool {
	return len(values) == 1 && strings.Trim(values[0], " \t") == "*"
}
