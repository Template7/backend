package types

import "encoding/json"

// HeaderIdempotencyKey: optional on deposit, withdraw and transfer. A request
// repeated with the same key (e.g. a retry after a timeout) is carried out once.
const HeaderIdempotencyKey = "Idempotency-Key"

type HttpGetWalletResp struct {
	HttpRespBase
	Data HttpGetUserWalletsRespData `json:"data"`
}

// Amounts are decimals with at most the currency's minor units (usd, ntd, cny: 2;
// jpy: 0). They may be sent as a JSON number (100, 12.5) or string ("12.50").

type HttpWalletWithdrawReq struct {
	Currency string      `json:"currency" binding:"required,currency" example:"usd"`
	Amount   json.Number `json:"amount" binding:"required" swaggertype:"string" example:"12.50"`
	Note     string      `json:"note" binding:"max=255"`
}

type HttpWalletDepositReq struct {
	Currency string      `json:"currency" binding:"required,currency" example:"usd"`
	Amount   json.Number `json:"amount" binding:"required" swaggertype:"string" example:"12.50"`
	Note     string      `json:"note" binding:"max=255"`
}

type HttpTransferMoneyReq struct {
	FromWalletId string      `json:"fromWalletId" binding:"required,max=36" example:"4eb4a439-af97-46e4-8a0c-6d568281c43a"`
	ToWalletId   string      `json:"toWalletId" binding:"required,max=36" example:"d53ce74f-5f74-4c78-b3ca-1e1d2f7fa43d"`
	Currency     string      `json:"currency" binding:"required,currency" example:"usd"`
	Amount       json.Number `json:"amount" binding:"required" swaggertype:"string" example:"12.50"`
	Note         string      `json:"note" binding:"max=255"`
}

type HttpGetWalletBalanceHistoryResp struct {
	HttpRespBase
	Data []HttpGetWalletBalanceHistoryData `json:"data"`
	// NextCursor fetches the next page (?cursor=); empty on the last page.
	NextCursor string `json:"nextCursor" example:"1868470184529121280"`
}

type HttpGetWalletBalanceHistoryData struct {
	Direction     string `json:"direction" example:"deposit"` // one of deposit, withdraw, transferIn, transferOut
	Currency      string `json:"currency" example:"ntd"`
	Amount        string `json:"amount" example:"100"`
	BalanceBefore string `json:"balanceBefore" example:"10"`
	BalanceAfter  string `json:"balanceAfter" example:"110"`
	Timestamp     int64  `json:"timestamp"`
	Note          string `json:"note"`
}

type HttpGetWalletBalanceHistoryByCurrencyResp struct {
	HttpRespBase
	Data []HttpGetWalletBalanceHistoryByCurrencyData `json:"data"`
	// NextCursor fetches the next page (?cursor=); empty on the last page.
	NextCursor string `json:"nextCursor" example:"1868470184529121280"`
}

type HttpGetWalletBalanceHistoryByCurrencyData struct {
	Direction     string `json:"direction" example:"deposit"` // one of deposit, withdraw, transferIn, transferOut
	Amount        string `json:"amount" example:"100"`
	BalanceBefore string `json:"balanceBefore" example:"10"`
	BalanceAfter  string `json:"balanceAfter" example:"110"`
	Timestamp     int64  `json:"timestamp"`
	Note          string `json:"note"`
}

// HttpHistoryQuery is the query string of the history endpoints.
type HttpHistoryQuery struct {
	Cursor string `form:"cursor" binding:"omitempty,numeric,max=20"`
	Limit  int    `form:"limit" binding:"omitempty,min=1,max=200"`
}
