package handler

import (
	"context"
	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/currency"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/wallet"
	walletV1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/gin-gonic/gin"
)

// maxIdempotencyKeyLen matches the idempotency_key column.
const maxIdempotencyKeyLen = 64

type WalletController struct {
	service wallet.Service
}

func NewWalletController(service wallet.Service) *WalletController {
	return &WalletController{service: service}
}

// moneyRequest builds the service request from the parts every money endpoint
// shares; on failure the response is already written. idempotent says whether
// the endpoint honours the Idempotency-Key header; the others ignore it.
func moneyRequest(c *gin.Context, idempotent bool, walletId, toWalletId, cur string, amount string, note string) (wallet.MoneyRequest, bool) {
	userId, ok := currentUserId(c)
	if !ok {
		return wallet.MoneyRequest{}, false
	}
	var key string
	if idempotent {
		key = c.GetHeader(types.HeaderIdempotencyKey)
		if len(key) > maxIdempotencyKeyLen {
			response.BadRequest(c, "Idempotency-Key longer than 64 characters")
			return wallet.MoneyRequest{}, false
		}
	}
	parsed, _ := currency.Parse(cur) // validated by the "currency" binding
	return wallet.MoneyRequest{
		UserId:         userId,
		WalletId:       walletId,
		ToWalletId:     toWalletId,
		Currency:       parsed,
		Amount:         amount,
		Note:           note,
		IdempotencyKey: key,
	}, true
}

// GetWallet
// @Summary Get wallet
// @Tags User
// @version 1.0
// @Success 200 {object} types.HttpGetWalletResp "Response"
// @failure 404 {object} types.HttpRespError "wallet not found"
// @Security BearerAuth
// @Param walletId path string true "Wallet ID"
// @Router /api/v1/wallets/{walletId} [get]
func (w *WalletController) GetWallet(c *gin.Context) {
	userId, ok := currentUserId(c)
	if !ok {
		return
	}
	data, err := w.service.GetWallet(c.Request.Context(), userId, c.Param("walletId"))
	if err != nil {
		response.Error(c, err)
		return
	}

	response.JSON(c, types.HttpGetWalletResp{
		HttpRespBase: response.Ok(c),
		Data: types.HttpGetUserWalletsRespData{
			Id:       data.GetId(),
			Balances: toBalances(data.GetBalances()),
		},
	})
}

// Deposit
// @Summary Deposit into a wallet (admin)
// @Description Adds money to any wallet. Admin only: users can't create money.
// @Tags Admin
// @version 1.0
// @Param request body types.HttpWalletDepositReq true "Request"
// @Param Idempotency-Key header string false "Carry out a repeated request only once (max 64 chars)"
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 400 {object} types.HttpRespError "invalid body, or the balance would pass its maximum (code 1063)"
// @failure 404 {object} types.HttpRespError "wallet not found"
// @failure 422 {object} types.HttpRespError "Idempotency-Key reused for a different request"
// @Security BearerAuth
// @Param walletId path string true "Wallet ID"
// @Router /admin/v1/wallets/{walletId}/deposit [post]
func (w *WalletController) Deposit(c *gin.Context) {
	var req types.HttpWalletDepositReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	mr, ok := moneyRequest(c, true, c.Param("walletId"), "", req.Currency, req.Amount.String(), req.Note)
	if !ok {
		return
	}

	if err := w.service.Deposit(c.Request.Context(), mr); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}

// Transfer
// @Summary Wallet transfer
// @Tags User
// @version 1.0
// @Param request body types.HttpTransferMoneyReq true "Request"
// @Param Idempotency-Key header string false "Carry out a repeated request only once (max 64 chars)"
// @produce json
// @Success 200 {object} types.HttpRespBase "Response"
// @failure 400 {object} types.HttpRespError "invalid body, insufficient balance, or the receiver's balance would pass its maximum (code 1063)"
// @failure 404 {object} types.HttpRespError "source wallet not found or not owned by the caller (code 1042), or receiver wallet not found (code 1051)"
// @failure 409 {object} types.HttpRespError "the receiver's account is blocked or not activated (code 1064)"
// @failure 422 {object} types.HttpRespError "Idempotency-Key reused for a different request"
// @Security BearerAuth
// @Router /api/v1/transfer [post]
func (w *WalletController) Transfer(c *gin.Context) {
	var req types.HttpTransferMoneyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BindError(c, err)
		return
	}
	mr, ok := moneyRequest(c, true, req.FromWalletId, req.ToWalletId, req.Currency, req.Amount.String(), req.Note)
	if !ok {
		return
	}

	if err := w.service.Transfer(c.Request.Context(), mr); err != nil {
		response.Error(c, err)
		return
	}
	response.JSON(c, response.Ok(c))
}

// historyPage reads the query string and fetches one page of the caller's own
// wallet; on failure the response is already written.
func (w *WalletController) historyPage(c *gin.Context, cur *walletV1.Currency) (wallet.HistoryPage, bool) {
	userId, ok := currentUserId(c)
	if !ok {
		return wallet.HistoryPage{}, false
	}
	return w.fetchHistory(c, cur, func(ctx context.Context, q wallet.HistoryQuery) (wallet.HistoryPage, error) {
		return w.service.GetBalanceHistory(ctx, userId, c.Param("walletId"), q)
	})
}

func (w *WalletController) fetchHistory(c *gin.Context, cur *walletV1.Currency,
	fetch func(context.Context, wallet.HistoryQuery) (wallet.HistoryPage, error)) (wallet.HistoryPage, bool) {
	var q types.HttpHistoryQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.BadRequest(c, err.Error())
		return wallet.HistoryPage{}, false
	}
	page, err := fetch(c.Request.Context(), wallet.HistoryQuery{Currency: cur, Cursor: q.Cursor, Limit: q.Limit, Newest: q.Order == "desc"})
	if err != nil {
		response.Error(c, err)
		return wallet.HistoryPage{}, false
	}
	return page, true
}

func writeHistory(c *gin.Context, page wallet.HistoryPage) {
	data := make([]types.HttpGetWalletBalanceHistoryData, len(page.Entries))
	for i, h := range page.Entries {
		data[i] = types.HttpGetWalletBalanceHistoryData{
			Direction:     h.Direction.String(),
			Currency:      h.Currency.String(),
			Amount:        h.Amount,
			BalanceBefore: h.BalanceBefore,
			BalanceAfter:  h.BalanceAfter,
			Timestamp:     h.Timestamp,
			Note:          h.Note,
		}
	}
	response.JSON(c, types.HttpGetWalletBalanceHistoryResp{
		HttpRespBase: response.Ok(c),
		Data:         data,
		NextCursor:   page.NextCursor,
	})
}

// GetWalletBalanceHistory
// @Summary Get wallet balance record
// @Description One page of the history, oldest first, or newest first with ?order=desc. Pass nextCursor as ?cursor= for the next page.
// @Tags User
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGetWalletBalanceHistoryResp "Response"
// @failure 400 {object} types.HttpRespError
// @Security BearerAuth
// @Param walletId path string true "Wallet ID"
// @Param cursor query string false "nextCursor of the previous page"
// @Param order query string false "asc: oldest first (default); desc: newest first" Enums(asc, desc)
// @Param limit query int false "page size, 1-200 (default 50)"
// @Router /api/v1/wallets/{walletId}/history [get]
func (w *WalletController) GetWalletBalanceHistory(c *gin.Context) {
	if page, ok := w.historyPage(c, nil); ok {
		writeHistory(c, page)
	}
}

// AdminGetWalletBalanceHistory
// @Summary Get any wallet's balance record
// @Description One page of the history of any user's wallet, oldest first, or newest first with ?order=desc. Pass nextCursor as ?cursor= for the next page.
// @Tags Admin
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGetWalletBalanceHistoryResp "Response"
// @failure 400 {object} types.HttpRespError
// @failure 404 {object} types.HttpRespError "wallet not found"
// @Security BearerAuth
// @Param walletId path string true "Wallet ID"
// @Param cursor query string false "nextCursor of the previous page"
// @Param order query string false "asc: oldest first (default); desc: newest first" Enums(asc, desc)
// @Param limit query int false "page size, 1-200 (default 50)"
// @Router /admin/v1/wallets/{walletId}/history [get]
func (w *WalletController) AdminGetWalletBalanceHistory(c *gin.Context) {
	page, ok := w.fetchHistory(c, nil, func(ctx context.Context, q wallet.HistoryQuery) (wallet.HistoryPage, error) {
		return w.service.GetAnyBalanceHistory(ctx, c.Param("walletId"), q)
	})
	if ok {
		writeHistory(c, page)
	}
}

// GetWalletBalanceHistoryByCurrency
// @Summary Get wallet balance record
// @Description One page of the history in one currency, oldest first, or newest first with ?order=desc. Pass nextCursor as ?cursor= for the next page.
// @Tags User
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGetWalletBalanceHistoryByCurrencyResp "Response"
// @failure 400 {object} types.HttpRespError
// @Security BearerAuth
// @Param walletId path string true "Wallet ID"
// @Param currency path string true "Currency" Enums(ntd, usd, jpy, cny)
// @Param cursor query string false "nextCursor of the previous page"
// @Param order query string false "asc: oldest first (default); desc: newest first" Enums(asc, desc)
// @Param limit query int false "page size, 1-200 (default 50)"
// @Router /api/v1/wallets/{walletId}/currencies/{currency}/history [get]
func (w *WalletController) GetWalletBalanceHistoryByCurrency(c *gin.Context) {
	cur, ok := currency.Parse(c.Param("currency"))
	if !ok {
		response.BadRequest(c, "unsupported currency: "+c.Param("currency"))
		return
	}
	page, ok := w.historyPage(c, &cur)
	if !ok {
		return
	}

	data := make([]types.HttpGetWalletBalanceHistoryByCurrencyData, len(page.Entries))
	for i, h := range page.Entries {
		data[i] = types.HttpGetWalletBalanceHistoryByCurrencyData{
			Direction:     h.Direction.String(),
			Amount:        h.Amount,
			BalanceBefore: h.BalanceBefore,
			BalanceAfter:  h.BalanceAfter,
			Timestamp:     h.Timestamp,
			Note:          h.Note,
		}
	}

	response.JSON(c, types.HttpGetWalletBalanceHistoryByCurrencyResp{
		HttpRespBase: response.Ok(c),
		Data:         data,
		NextCursor:   page.NextCursor,
	})
}

// GetUserWallets
// @Summary Get user wallets
// @Tags User
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGetUserWalletsResp "Response"
// @failure 400 {object} types.HttpRespError
// @Security BearerAuth
// @Router /api/v1/me/wallets [get]
func (w *WalletController) GetUserWallets(c *gin.Context) {
	if userId, ok := currentUserId(c); ok {
		w.writeUserWallets(c, userId)
	}
}

// AdminGetUserWallets
// @Summary Get a user's wallets
// @Description The wallets and balances of any user; empty for an unknown user.
// @Tags Admin
// @version 1.0
// @produce json
// @Success 200 {object} types.HttpGetUserWalletsResp "Response"
// @failure 400 {object} types.HttpRespError
// @Security BearerAuth
// @Param userId path string true "User ID"
// @Router /admin/v1/users/{userId}/wallets [get]
func (w *WalletController) AdminGetUserWallets(c *gin.Context) {
	w.writeUserWallets(c, c.Param("userId"))
}

func (w *WalletController) writeUserWallets(c *gin.Context, userId string) {
	uws, err := w.service.GetUserWallets(c.Request.Context(), userId)
	if err != nil {
		response.Error(c, err)
		return
	}
	rd := make([]types.HttpGetUserWalletsRespData, len(uws))
	for i, uw := range uws {
		rd[i] = types.HttpGetUserWalletsRespData{
			Id:       uw.Id,
			Balances: toBalances(uw.Balances),
		}
	}

	response.JSON(c, types.HttpGetUserWalletsResp{
		HttpRespBase: response.Ok(c),
		Data:         rd,
	})
}
