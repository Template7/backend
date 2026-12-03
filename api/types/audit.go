package types

import "encoding/json"

type HttpAuditLogQuery struct {
	ActorId  string `form:"actorId" binding:"omitempty,uuid"`
	TargetId string `form:"targetId" binding:"omitempty,uuid"`
	Cursor   string `form:"cursor" binding:"max=20"`
	Limit    int    `form:"limit" binding:"omitempty,min=1,max=200"`
}

type HttpAuditLogResp struct {
	HttpRespBase
	Data []HttpAuditEntry `json:"data"`
	// NextCursor fetches the next (older) page (?cursor=); empty on the last page.
	NextCursor string `json:"nextCursor" example:"1234"`
}

type HttpAuditEntry struct {
	Id      int64  `json:"id" example:"1235"`
	ActorId string `json:"actorId" example:"0190a000-0000-7000-8000-0000000ad818"`
	// Action: user.create, user.delete, user.status, user.activate,
	// user.activationCode, wallet.deposit or deposit.reject
	Action string `json:"action" example:"user.status"`
	// TargetId is a user id, or a wallet id for wallet.deposit and deposit.reject
	TargetId  string          `json:"targetId" example:"f47ac10b-58cc-0372-8567-0e02b2c3d479"`
	Detail    json.RawMessage `json:"detail" swaggertype:"object"`
	CreatedAt int64           `json:"createdAt" example:"1764682120000"` // unix ms
}
