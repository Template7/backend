package types

import "encoding/json"

// HttpWalletRequestReq asks for a deposit or a withdrawal.
type HttpWalletRequestReq struct {
	Currency string      `json:"currency" binding:"required,currency" example:"usd"`
	Amount   json.Number `json:"amount" binding:"required" swaggertype:"string" example:"12.50"`
	Note     string      `json:"note" binding:"max=255" example:"bank transfer ref 8812"`
}

type HttpRejectRequestReq struct {
	Reason string `json:"reason" binding:"max=255" example:"no matching bank transfer"`
}

type HttpWalletRequestQuery struct {
	Status string `form:"status" binding:"omitempty,oneof=pending approved rejected cancelled"`
	Cursor string `form:"cursor" binding:"omitempty,numeric,max=20"`
	Limit  int    `form:"limit" binding:"omitempty,min=1,max=200"`
}

type HttpAdminWalletRequestQuery struct {
	HttpWalletRequestQuery
	UserId string `form:"userId" binding:"omitempty,uuid"`
}

type HttpWalletRequestResp struct {
	HttpRespBase
	Data HttpWalletRequest `json:"data"`
}

type HttpWalletRequestListResp struct {
	HttpRespBase
	Data []HttpWalletRequest `json:"data"`
	// NextCursor fetches the next (older) page (?cursor=); empty on the last page.
	NextCursor string `json:"nextCursor" example:"1868470184529121280"`
}

// HttpWalletRequest is a deposit or withdraw request.
type HttpWalletRequest struct {
	Id string `json:"id" example:"1868470184529121281"`
	// Kind: deposit or withdraw
	Kind     string `json:"kind" example:"deposit"`
	UserId   string `json:"userId" example:"f47ac10b-58cc-0372-8567-0e02b2c3d479"`
	WalletId string `json:"walletId" example:"4eb4a439-af97-46e4-8a0c-6d568281c43a"`
	Currency string `json:"currency" example:"usd"`
	Amount   string `json:"amount" example:"12.5"`
	Note     string `json:"note" example:"bank transfer ref 8812"`
	// Status: pending, approved, rejected or cancelled
	Status string `json:"status" example:"pending"`
	// ReviewedBy is the admin who approved or rejected it
	ReviewedBy string `json:"reviewedBy,omitempty" example:"0190a000-0000-7000-8000-0000000ad818"`
	// ReviewNote is the reason given for a rejection
	ReviewNote string `json:"reviewNote,omitempty" example:"no matching bank transfer"`
	ReviewedAt int64  `json:"reviewedAt,omitempty" example:"1764682120000"` // unix ms
	// HistoryId is the wallet history entry of an approved request
	HistoryId string `json:"historyId,omitempty" example:"1868470184529121290"`
	CreatedAt int64  `json:"createdAt" example:"1764682120000"` // unix ms
}
