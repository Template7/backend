package handler

import (
	"strconv"

	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/wallet"
	"github.com/gin-gonic/gin"
)

// Users ask for deposits and withdrawals; the admin approves or rejects them.
// Both kinds share the handlers below; the routes differ only in the kind.

// RequestDeposit
// @Summary Request a deposit
// @Description Asks for money to be added to one of your wallets. Nothing moves until the admin approves it; then it shows in the wallet history.
// @Tags User
// @version 1.0
// @Param walletId path string true "Wallet ID"
// @Param request body types.HttpWalletRequestReq true "Request"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "the request, status pending"
// @failure 400 {object} types.HttpRespError "invalid body"
// @failure 404 {object} types.HttpRespError "wallet not found or not yours"
// @failure 409 {object} types.HttpRespError "too many deposit requests waiting for approval (code 1065)"
// @Security BearerAuth
// @Router /api/v1/wallets/{walletId}/deposit-requests [post]
func (w *WalletController) RequestDeposit(c *gin.Context) {
	w.request(c, models.RequestDeposit)
}

// ListMyDepositRequests
// @Summary List your deposit requests
// @Tags User
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpWalletRequestListResp "newest first"
// @Security BearerAuth
// @Router /api/v1/me/deposit-requests [get]
func (w *WalletController) ListMyDepositRequests(c *gin.Context) {
	w.listMyRequests(c, models.RequestDeposit)
}

// CancelDepositRequest
// @Summary Cancel a deposit request
// @Description Only while it is pending.
// @Tags User
// @version 1.0
// @Param requestId path string true "Request ID"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status cancelled"
// @failure 404 {object} types.HttpRespError "not found or not yours (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /api/v1/me/deposit-requests/{requestId}/cancel [post]
func (w *WalletController) CancelDepositRequest(c *gin.Context) {
	w.cancelRequest(c, models.RequestDeposit)
}

// ListDepositRequests
// @Summary List deposit requests (admin)
// @Description Use ?status=pending for the requests waiting for review.
// @Tags Admin
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param userId query string false "only this user's requests"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpWalletRequestListResp "newest first"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests [get]
func (w *WalletController) ListDepositRequests(c *gin.Context) {
	w.listRequests(c, models.RequestDeposit)
}

// ApproveDepositRequest
// @Summary Approve a deposit request (admin)
// @Description Adds the money to the wallet now, with a history entry and an audit entry.
// @Tags Admin
// @version 1.0
// @Param requestId path string true "Request ID"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status approved"
// @failure 400 {object} types.HttpRespError "the balance would pass its maximum (code 1063); the request stays pending"
// @failure 404 {object} types.HttpRespError "request not found (code 1066), or its wallet no longer exists"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests/{requestId}/approve [post]
func (w *WalletController) ApproveDepositRequest(c *gin.Context) {
	w.approveRequest(c, models.RequestDeposit)
}

// RejectDepositRequest
// @Summary Reject a deposit request (admin)
// @Tags Admin
// @version 1.0
// @Param requestId path string true "Request ID"
// @Param request body types.HttpRejectRequestReq false "Reason, shown to the user"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status rejected"
// @failure 404 {object} types.HttpRespError "request not found (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/deposit-requests/{requestId}/reject [post]
func (w *WalletController) RejectDepositRequest(c *gin.Context) {
	w.rejectRequest(c, models.RequestDeposit)
}

// RequestWithdraw
// @Summary Request a withdraw
// @Description Asks for money to be taken out of one of your wallets. Nothing moves until the admin approves it; the balance is checked again then.
// @Tags User
// @version 1.0
// @Param walletId path string true "Wallet ID"
// @Param request body types.HttpWalletRequestReq true "Request"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "the request, status pending"
// @failure 400 {object} types.HttpRespError "invalid body, or more than the current balance"
// @failure 404 {object} types.HttpRespError "wallet not found or not yours"
// @failure 409 {object} types.HttpRespError "too many withdraw requests waiting for approval (code 1065)"
// @Security BearerAuth
// @Router /api/v1/wallets/{walletId}/withdraw-requests [post]
func (w *WalletController) RequestWithdraw(c *gin.Context) {
	w.request(c, models.RequestWithdraw)
}

// ListMyWithdrawRequests
// @Summary List your withdraw requests
// @Tags User
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpWalletRequestListResp "newest first"
// @Security BearerAuth
// @Router /api/v1/me/withdraw-requests [get]
func (w *WalletController) ListMyWithdrawRequests(c *gin.Context) {
	w.listMyRequests(c, models.RequestWithdraw)
}

// CancelWithdrawRequest
// @Summary Cancel a withdraw request
// @Description Only while it is pending.
// @Tags User
// @version 1.0
// @Param requestId path string true "Request ID"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status cancelled"
// @failure 404 {object} types.HttpRespError "not found or not yours (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /api/v1/me/withdraw-requests/{requestId}/cancel [post]
func (w *WalletController) CancelWithdrawRequest(c *gin.Context) {
	w.cancelRequest(c, models.RequestWithdraw)
}

// ListWithdrawRequests
// @Summary List withdraw requests (admin)
// @Description Use ?status=pending for the requests waiting for review.
// @Tags Admin
// @version 1.0
// @Param status query string false "pending, approved, rejected or cancelled"
// @Param userId query string false "only this user's requests"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "page size, 1-200 (default 50)"
// @produce json
// @Success 200 {object} types.HttpWalletRequestListResp "newest first"
// @Security BearerAuth
// @Router /admin/v1/withdraw-requests [get]
func (w *WalletController) ListWithdrawRequests(c *gin.Context) {
	w.listRequests(c, models.RequestWithdraw)
}

// ApproveWithdrawRequest
// @Summary Approve a withdraw request (admin)
// @Description Takes the money out of the wallet now, with a history entry and an audit entry.
// @Tags Admin
// @version 1.0
// @Param requestId path string true "Request ID"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status approved"
// @failure 400 {object} types.HttpRespError "insufficient balance (the user spent it meanwhile); the request stays pending"
// @failure 404 {object} types.HttpRespError "request not found (code 1066), or its wallet no longer exists"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/withdraw-requests/{requestId}/approve [post]
func (w *WalletController) ApproveWithdrawRequest(c *gin.Context) {
	w.approveRequest(c, models.RequestWithdraw)
}

// RejectWithdrawRequest
// @Summary Reject a withdraw request (admin)
// @Tags Admin
// @version 1.0
// @Param requestId path string true "Request ID"
// @Param request body types.HttpRejectRequestReq false "Reason, shown to the user"
// @produce json
// @Success 200 {object} types.HttpWalletRequestResp "status rejected"
// @failure 404 {object} types.HttpRespError "request not found (code 1066)"
// @failure 409 {object} types.HttpRespError "already approved, rejected or cancelled (code 1067)"
// @Security BearerAuth
// @Router /admin/v1/withdraw-requests/{requestId}/reject [post]
func (w *WalletController) RejectWithdrawRequest(c *gin.Context) {
	w.rejectRequest(c, models.RequestWithdraw)
}

func (w *WalletController) request(c *gin.Context, kind string) {
	var req types.HttpWalletRequestReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	mr, ok := moneyRequest(c, false, c.Param("walletId"), "", req.Currency, req.Amount.String(), req.Note)
	if !ok {
		return
	}
	r, err := w.service.Request(c.Request.Context(), kind, mr)
	respondRequest(c, r, err)
}

func (w *WalletController) listMyRequests(c *gin.Context, kind string) {
	var q types.HttpWalletRequestQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	w.list(c, kind, userId, q)
}

func (w *WalletController) cancelRequest(c *gin.Context, kind string) {
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	r, err := w.service.CancelRequest(c.Request.Context(), kind, userId, c.Param("requestId"))
	respondRequest(c, r, err)
}

func (w *WalletController) listRequests(c *gin.Context, kind string) {
	var q types.HttpAdminWalletRequestQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	w.list(c, kind, q.UserId, q.HttpWalletRequestQuery)
}

func (w *WalletController) approveRequest(c *gin.Context, kind string) {
	adminId, ok := currentUserId(c)
	if !ok {
		return
	}
	r, err := w.service.ApproveRequest(c.Request.Context(), kind, adminId, c.Param("requestId"))
	respondRequest(c, r, err)
}

func (w *WalletController) rejectRequest(c *gin.Context, kind string) {
	var req types.HttpRejectRequestReq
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
	r, err := w.service.RejectRequest(c.Request.Context(), kind, adminId, c.Param("requestId"), req.Reason)
	respondRequest(c, r, err)
}

func (w *WalletController) list(c *gin.Context, kind, userId string, q types.HttpWalletRequestQuery) {
	page, err := w.service.ListRequests(c.Request.Context(), wallet.RequestQuery{
		Kind: kind, UserId: userId, Status: q.Status, Cursor: q.Cursor, Limit: q.Limit,
	})
	if err != nil {
		response.Error(c, err)
		return
	}
	data := make([]types.HttpWalletRequest, len(page.Requests))
	for i, r := range page.Requests {
		data[i] = toHttpWalletRequest(r)
	}
	response.JSON(c, types.HttpWalletRequestListResp{HttpRespBase: response.Ok(c), Data: data, NextCursor: page.NextCursor})
}

func respondRequest(c *gin.Context, r wallet.WalletRequest, err error) {
	if err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, types.HttpWalletRequestResp{HttpRespBase: response.Ok(c), Data: toHttpWalletRequest(r)})
}

func toHttpWalletRequest(r wallet.WalletRequest) types.HttpWalletRequest {
	out := types.HttpWalletRequest{
		Id: strconv.FormatInt(r.Id, 10), Kind: r.Kind, UserId: r.UserId, WalletId: r.WalletId,
		Currency: r.Currency, Amount: r.Amount.String(), Note: r.Note, Status: r.Status,
		ReviewNote: r.ReviewNote, CreatedAt: r.CreatedAt.UnixMilli(),
	}
	if r.ReviewedBy != nil {
		out.ReviewedBy = *r.ReviewedBy
	}
	if r.ReviewedAt != nil {
		out.ReviewedAt = r.ReviewedAt.UnixMilli()
	}
	if r.HistoryId != nil {
		out.HistoryId = strconv.FormatInt(*r.HistoryId, 10)
	}
	return out
}
