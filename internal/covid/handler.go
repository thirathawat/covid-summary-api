package covid

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// NewHandler registers the service routes and validates the case feed URL.
// Only summary requests contact the feed.
func NewHandler(source string) (*gin.Engine, error) {
	if err := validateSource(source); err != nil {
		return nil, err
	}
	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.RedirectTrailingSlash = false
	router.UseEscapedPath = true
	if err := router.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	router.Use(gin.CustomRecoveryWithWriter(nil, recoverRequest), logResponse)
	router.NoRoute(func(c *gin.Context) {
		// Commit HEAD headers before Gin renders its default 404 body.
		if c.Request.Method == http.MethodHead {
			c.Header("Content-Type", gin.MIMEPlain)
			c.AbortWithStatus(http.StatusNotFound)
		}
	})

	methods := []string{http.MethodGet, http.MethodHead}
	router.Match(methods, "/", evaluatePreconditions, func(c *gin.Context) {
		writeJSON(c, http.StatusOK, gin.H{"message": "COVID API"})
	})
	router.Match(methods, "/healthz", evaluatePreconditions, func(c *gin.Context) {
		c.Header("Content-Type", "text/plain; charset=utf-8")
		if c.Request.Method == http.MethodHead {
			return
		}
		c.String(http.StatusOK, "OK")
	})

	client := newFeedClient()
	router.Match(methods, "/covid/summary", func(c *gin.Context) {
		ctx := c.Request.Context()
		start := time.Now()
		result, err := fetchSummary(ctx, client, source)
		if err != nil {
			const message = "failed to fetch COVID data"
			slog.WarnContext(ctx, message, "reason", err, "duration", time.Since(start))
			writeJSON(c, http.StatusServiceUnavailable, gin.H{"message": message, "timestamp": time.Now().Unix()})
			return
		}
		// Failed requests take precedence over conditions (RFC 9110 section 13.2.1).
		evaluatePreconditions(c)
		if !c.IsAborted() {
			writeJSON(c, http.StatusOK, result)
		}
	})
	return router, nil
}

func recoverRequest(c *gin.Context, _ any) {
	// Panic values and request dumps can contain private feed or request data.
	slog.ErrorContext(c.Request.Context(), "HTTP handler panicked", "route", c.FullPath())
	c.AbortWithStatus(http.StatusInternalServerError)
}

func logResponse(c *gin.Context) {
	start := time.Now()
	c.Header("Cache-Control", "no-store")
	c.Next()

	ctx := c.Request.Context()
	if len(c.Errors) != 0 {
		slog.WarnContext(ctx, "response write failed", "route", c.FullPath())
		return
	}
	if c.Writer.Status() == http.StatusOK {
		slog.InfoContext(ctx, "served request", "route", c.FullPath(), "method", c.Request.Method, "duration", time.Since(start))
	}
}

func writeJSON(c *gin.Context, status int, body any) {
	c.Header("Content-Type", gin.MIMEJSON)
	if c.Request.Method == http.MethodHead {
		c.Status(status)
		return
	}
	c.JSON(status, body)
}
