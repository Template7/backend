package types

type HttpDashboardSummaryResp struct {
	HttpRespBase
	Data HttpDashboardSummary `json:"data"`
}

// HttpDashboardSummary: accounts with the admin role aren't counted as users.
type HttpDashboardSummary struct {
	Users HttpDashboardUsers `json:"users"`
	// Balances: all money held, per currency; count is the wallets holding some.
	Balances []HttpCurrencyTotal `json:"balances"`
	// PendingDeposits: deposit requests waiting for review, per currency.
	PendingDeposits []HttpCurrencyTotal `json:"pendingDeposits"`
	// PendingWithdraws: withdraw requests waiting for review, per currency.
	PendingWithdraws []HttpCurrencyTotal `json:"pendingWithdraws"`
	// Today: activity so far today (UTC).
	Today HttpDashboardDay `json:"today"`
}

type HttpDashboardUsers struct {
	Total       int64 `json:"total" example:"120"`
	Initialized int64 `json:"initialized" example:"8"` // created, not yet activated
	Activated   int64 `json:"activated" example:"110"`
	Blocked     int64 `json:"blocked" example:"2"`
}

type HttpCurrencyTotal struct {
	Currency string `json:"currency" example:"usd"`
	Count    int64  `json:"count" example:"3"`
	Amount   string `json:"amount" example:"1250.5"`
}

type HttpDashboardActivityQuery struct {
	Days int `form:"days" binding:"omitempty,min=1,max=90"`
}

type HttpDashboardActivityResp struct {
	HttpRespBase
	// Data: one entry per UTC day, oldest first, today last.
	Data []HttpDashboardDay `json:"data"`
}

// HttpDashboardDay is one UTC day; count is the number of operations.
type HttpDashboardDay struct {
	Date      string              `json:"date" example:"2026-12-03"`
	NewUsers  int64               `json:"newUsers" example:"4"`
	Deposits  []HttpCurrencyTotal `json:"deposits"`
	Withdraws []HttpCurrencyTotal `json:"withdraws"`
	Transfers []HttpCurrencyTotal `json:"transfers"`
}
