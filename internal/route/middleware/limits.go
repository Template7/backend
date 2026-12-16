package middleware

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/gin-gonic/gin"
)

const (
	defaultMaxBodyBytes = 1 << 20
	rateWindow          = time.Minute
)

// LimitBody caps the request body: a declared Content-Length over the limit is
// refused at once (413); a longer chunked body fails when read.
func (m *Controller) LimitBody(c *gin.Context) {
	if c.Request.ContentLength > m.maxBodyBytes {
		response.Error(c, t7Error.PayloadTooLarge)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, m.maxBodyBytes)
	c.Next()
}

// RateLimit allows limit requests per minute per key; key(c) == "" skips the
// check. Over the limit it answers 429 with Retry-After. If Redis is down the
// request is let through (fail open, like the login limits).
func (m *Controller) RateLimit(name string, limit int, key func(c *gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		k := key(c)
		if k == "" || limit <= 0 {
			c.Next()
			return
		}
		n, err := m.cache.CountRequest(c.Request.Context(), name+":"+k, rateWindow)
		if err != nil {
			m.log.WithContext(c).WithError(err).With("limit", name).Error("fail to count request, not limiting")
			c.Next()
			return
		}
		if n > int64(limit) {
			c.Header("Retry-After", strconv.Itoa(int(rateWindow.Seconds())))
			response.Error(c, t7Error.TooManyRequests.WithDetail(name))
			return
		}
		c.Next()
	}
}

// ByUser keys a rate limit by the authenticated user (use after AuthToken).
func ByUser(c *gin.Context) string {
	id, _ := CurrentUserId(c)
	return id
}

// ByIp keys a rate limit by the client IP (see service.trustedProxies).
func ByIp(c *gin.Context) string {
	return c.ClientIP()
}

// Timeout cancels the request's context after d, so a slow query or lock wait
// stops instead of holding a database connection; d <= 0 sets no limit.
func Timeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if d <= 0 {
			c.Next()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
