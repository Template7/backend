package handler

import (
	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/audit"
	"github.com/Template7/backend/internal/route/response"
	"github.com/gin-gonic/gin"
)

type AuditController struct {
	service audit.Service
}

func NewAuditController(service audit.Service) *AuditController {
	return &AuditController{service: service}
}

// ListAuditLog
// @Summary List the audit log
// @Description Admin actions and deposits, newest first.
// @Tags V1,Admin
// @version 1.0
// @Param actorId query string false "only entries by this admin"
// @Param targetId query string false "only entries about this user (or wallet, for deposits)"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpAuditLogResp "Response"
// @failure 400 {object} types.HttpRespError "invalid query"
// @Security BearerAuth
// @Router /admin/v1/audit-log [get]
func (a *AuditController) ListAuditLog(c *gin.Context) {
	var q types.HttpAuditLogQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	rows, next, err := a.service.List(c.Request.Context(), audit.Filter{
		ActorId: q.ActorId, TargetId: q.TargetId, Cursor: q.Cursor, Limit: q.Limit,
	})
	if err != nil {
		response.Error(c, err)
		return
	}
	data := make([]types.HttpAuditEntry, len(rows))
	for i, r := range rows {
		data[i] = types.HttpAuditEntry{
			Id: r.Id, ActorId: r.ActorId, Action: r.Action, TargetId: r.TargetId,
			Detail: r.Detail, CreatedAt: r.CreatedAt.UnixMilli(),
		}
	}
	response.JSON(c, types.HttpAuditLogResp{HttpRespBase: response.Ok(c), Data: data, NextCursor: next})
}
