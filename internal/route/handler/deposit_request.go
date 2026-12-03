package handler

import (
	"strconv"

	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/wallet"
	"github.com/gin-gonic/gin"
)

// RequestDeposit
// @Summary Request a deposit
// @Description Asks for money to be added to one of your wallets. Nothing moves until the admin approves it; then it shows in the wallet history.
// @Tags V1,Wallet
// @version 1.0
// @Param walletId path string true "Wallet ID"
// @Param request body types.HttpDepositRequestReq true "Request"
// @produce json
// @Success 200 {object} types.HttpDepositRequestResp "the request, status pending"
// @failure 400 {object} types.HttpRespError "invalid body"
// @failure 404 {object} types.HttpRespError "wallet not found or not yours"
// @failure 409 {object} types.HttpRespError "too many requests waiting for approval (code 1065)"
// @Security BearerAuth
// @Router /api/v1/wallets/{walletId}/deposit-requests [post]
func (w *WalletController) RequestDeposit(c *gin.Context) {
	var req types.HttpDepositRequestReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	mr, ok := moneyRequest(c, c.Param("walletId"), "", req.Currency, req.Amount.String(), req.Note)
	if !ok {
		return
	}
	r, err := w.service.RequestDeposit(c.Request.Context(), mr)
	respondDepositRequest(c, r, err)
}

// ListMyDepositRequests
// @Summary List your deposit requests
// @Tags V1,Wallet
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpDepositRequestListResp "newest first"
// @Security BearerAuth
// @Router /api/v1/deposit-requests [get]
func (w *WalletController) ListMyDepositRequests(c *gin.Context) {
	var q types.HttpDepositRequestQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	w.listDepositRequests(c, userId, q)
}

// CancelDepositRequest
// @Summary Cancel a deposit request
// @Description Only while it is pending.
// @Tags V1,Wallet
// @version 1.0
// @Param requestId path string true "Deposit request ID"
// @produce json
// @Success 200 {object} types.HttpDepositRequestResp "status cancelled"
// @failure 404 {object} types.HttpRespError "not found or not yours (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /api/v1/deposit-requests/{requestId}/cancel [post]
func (w *WalletController) CancelDepositRequest(c *gin.Context) {
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	r, err := w.service.CancelDepositRequest(c.Request.Context(), userId, c.Param("requestId"))
	respondDepositRequest(c, r, err)
}

// ListDepositRequests
// @Summary List deposit requests (admin)
// @Description Use ?status=pending for the requests waiting for review.
// @Tags V1,Admin
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param userId query string false "only this user's requests"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpDepositRequestListResp "newest first"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests [get]
func (w *WalletController) ListDepositRequests(c *gin.Context) {
	var q types.HttpAdminDepositRequestQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	w.listDepositRequests(c, q.UserId, q.HttpDepositRequestQuery)
}

// ApproveDepositRequest
// @Summary Approve a deposit request (admin)
// @Description Adds the money to the wallet now, with a history entry and an audit entry.
// @Tags V1,Admin
// @version 1.0
// @Param requestId path string true "Deposit request ID"
// @produce json
// @Success 200 {object} types.HttpDepositRequestResp "status approved"
// @failure 400 {object} types.HttpRespError "the balance would pass its maximum (code 1063)"
// @failure 404 {object} types.HttpRespError "request not found (code 1066), or its wallet no longer exists"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests/{requestId}/approve [post]
func (w *WalletController) ApproveDepositRequest(c *gin.Context) {
	adminId, ok := currentUserId(c)
	if !ok {
		return
	}
	r, err := w.service.ApproveDepositRequest(c.Request.Context(), adminId, c.Param("requestId"))
	respondDepositRequest(c, r, err)
}

// RejectDepositRequest
// @Summary Reject a deposit request (admin)
// @Tags V1,Admin
// @version 1.0
// @Param requestId path string true "Deposit request ID"
// @Param request body types.HttpRejectDepositRequestReq false "Reason, shown to the user"
// @produce json
// @Success 200 {object} types.HttpDepositRequestResp "status rejected"
// @failure 404 {object} types.HttpRespError "request not found (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests/{requestId}/reject [post]
func (w *WalletController) RejectDepositRequest(c *gin.Context) {
	var req types.HttpRejectDepositRequestReq
	if c.Request.ContentLength != 0 { // the reason is optional
		if err := c.ShouldBindJSON(&req); err != nil {
			response.BindError(c, err)
			return
		}
	}
	adminId, ok := currentUserId(c)
	if !ok {
		return
	}
	r, err := w.service.RejectDepositRequest(c.Request.Context(), adminId, c.Param("requestId"), req.Reason)
	respondDepositRequest(c, r, err)
}

func (w *WalletController) listDepositRequests(c *gin.Context, userId string, q types.HttpDepositRequestQuery) {
	page, err := w.service.ListDepositRequests(c.Request.Context(), wallet.DepositRequestQuery{
		UserId: userId, Status: q.Status, Cursor: q.Cursor, Limit: q.Limit,
	})
	if err != nil {
		response.Error(c, err)
		return
	}
	data := make([]types.HttpDepositRequest, len(page.Requests))
	for i, r := range page.Requests {
		data[i] = toHttpDepositRequest(r)
	}
	response.JSON(c, types.HttpDepositRequestListResp{HttpRespBase: response.Ok(c), Data: data, NextCursor: page.NextCursor})
}

func respondDepositRequest(c *gin.Context, r wallet.DepositRequest, err error) {
	if err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, types.HttpDepositRequestResp{HttpRespBase: response.Ok(c), Data: toHttpDepositRequest(r)})
}

func toHttpDepositRequest(r wallet.DepositRequest) types.HttpDepositRequest {
	out := types.HttpDepositRequest{
		Id: strconv.FormatInt(r.Id, 10), UserId: r.UserId, WalletId: r.WalletId,
		Currency: r.Currency, Amount: r.Amount.String(), Note: r.Note, Status: r.Status,
		ReviewNote: r.ReviewNote, CreatedAt: r.CreatedAt.UnixMilli(),
	}
	if r.ReviewedBy != nil {
		out.ReviewedBy = *r.ReviewedBy
	}
	if r.ReviewedAt != nil {
		out.ReviewedAt = r.ReviewedAt.UnixMilli()
	}
	if r.DepositHistoryId != nil {
		out.DepositHistoryId = strconv.FormatInt(*r.DepositHistoryId, 10)
	}
	return out
}
