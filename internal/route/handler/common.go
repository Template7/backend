package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/gin-gonic/gin"
)

type hello struct {
	Message   string    `json:"message" example:"Hello"`
	Timestamp time.Time `json:"timestamp" example:"2021-07-24T20:01:25.874565+08:00"`
}

// HelloPage
// @Summary Hello Page
// @Tags Hello
// @version 1.0
// @produce json
// @Success 200 {object} hello
// @Router / [get]
func HelloPage(c *gin.Context) {
	c.JSON(http.StatusOK, hello{
		Message:   "hello",
		Timestamp: time.Now(),
	})
}

// NoRoute answers unknown paths with the usual JSON error envelope.
func NoRoute(c *gin.Context) {
	response.Error(c, t7Error.RouteNotFound)
}

const readinessTimeout = 2 * time.Second

type HealthController struct {
	db    db.Client
	cache cache.Interface
}

func NewHealthController(db db.Client, cache cache.Interface) *HealthController {
	return &HealthController{db: db, cache: cache}
}

// Live reports that the process is up (liveness probe); it checks nothing else,
// so a database outage doesn't get the pod restarted.
// @Summary Liveness
// @Tags Health
// @produce json
// @Success 200 {object} types.HttpRespBase
// @Router /healthz [get]
func (h *HealthController) Live(c *gin.Context) {
	response.JSON(c, response.Ok(c))
}

// Ready reports whether PostgreSQL and Redis answer (readiness probe).
// @Summary Readiness
// @Tags Health
// @produce json
// @Success 200 {object} types.HttpRespBase
// @failure 503 {object} types.HttpRespError "PostgreSQL or Redis unreachable"
// @Router /readyz [get]
func (h *HealthController) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readinessTimeout)
	defer cancel()

	if err := h.db.Ping(ctx); err != nil {
		response.Error(c, t7Error.NotReady.WithDetail("postgres: "+err.Error()))
		return
	}
	if err := h.cache.Ping(ctx); err != nil {
		response.Error(c, t7Error.NotReady.WithDetail("redis: "+err.Error()))
		return
	}
	response.JSON(c, response.Ok(c))
}
