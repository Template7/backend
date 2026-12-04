package middleware

import (
	"context"
	"strconv"
	"time"

	"github.com/Template7/backend/internal/route/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// traceIdKey is the context key the shared logger reads (it uses a plain string).
const traceIdKey = "traceId"

// Request assigns a server-generated request id (any id sent by the client is
// ignored) and puts it in the X-Request-Id response header and on both the gin
// context and the request context, so logs from services carry it.
func (m *Controller) Request(c *gin.Context) {
	uId := uuid.New().String()
	response.SetRequestId(c, uId)
	c.Set(traceIdKey, uId)
	//nolint:staticcheck // SA1029: the shared logger looks the trace id up by this string key
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), traceIdKey, uId))
	c.Next()
}

var requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
	Name:    "http_request_duration_seconds",
	Help:    "HTTP request latency by route, method and status.",
	Buckets: prometheus.DefBuckets,
}, []string{"method", "route", "status"})

// quietRoutes are probes and scrapes: measured, but successful calls aren't logged.
var quietRoutes = map[string]bool{"/healthz": true, "/readyz": true, "/metrics": true}

// AccessLog logs every request once it is done and records its latency.
func (m *Controller) AccessLog(c *gin.Context) {
	start := time.Now()
	c.Next()
	elapsed := time.Since(start)

	route := c.FullPath() // the pattern, e.g. /api/v1/wallets/:walletId, so metrics stay low-cardinality
	if route == "" {
		route = "unmatched"
	}
	status := c.Writer.Status()
	requestDuration.WithLabelValues(c.Request.Method, route, strconv.Itoa(status)).Observe(elapsed.Seconds())

	if quietRoutes[route] && status < 400 {
		return
	}
	log := m.log.WithContext(c).
		With("method", c.Request.Method).
		With("route", route).
		With("status", status).
		With("latencyMs", elapsed.Milliseconds()).
		With("clientIp", c.ClientIP()).
		With("bytes", c.Writer.Size())
	if claims, ok := CurrentClaims(c); ok {
		// trace a token across requests (jti) and a login across refreshes (sid)
		log = log.With("userId", claims.UserId).With("jti", claims.ID).With("sid", claims.Sid)
	}
	log.Info("request")
}
