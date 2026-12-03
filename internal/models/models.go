// Package models are the rows of the database tables. The schema itself lives
// in internal/db/migrations; keep the two in step (the db tests run every query
// against the migrated schema).
package models

import (
	"encoding/json"
	"time"

	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/shopspring/decimal"
)

// MaxNoteLen matches the note columns of the history tables.
const MaxNoteLen = 255

type User struct {
	Id        string // uuid
	Username  string
	Password  string   // bcrypt hash
	Info      UserInfo `gorm:"embedded"`
	Email     string
	Status    authV1.AccountStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (User) TableName() string { return "user" }

// UserInfo holds the fields users may change themselves.
type UserInfo struct {
	Nickname string
}

type Wallet struct {
	Id        string // uuid
	UserId    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (Wallet) TableName() string { return "wallet" }

// Money is an amount in one currency (lower-case currency name, e.g. "usd").
type Money struct {
	Currency string `gorm:"primaryKey"`
	Amount   decimal.Decimal
}

type Balance struct {
	WalletId  string `gorm:"primaryKey"`
	Money     `gorm:"embedded"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (Balance) TableName() string { return "balance" }

// WalletBalance is one balance of a wallet (query result).
type WalletBalance struct {
	WalletId string
	Currency string
	Amount   decimal.Decimal
}

// UserWalletBalance is one balance of one of a user's wallets (query result).
type UserWalletBalance struct {
	UserId   string
	WalletId string
	Currency string
	Amount   decimal.Decimal
}

type DepositHistory struct {
	Id            int64 // snowflake id
	WalletId      string
	Currency      string
	Amount        decimal.Decimal
	BalanceBefore decimal.Decimal
	BalanceAfter  decimal.Decimal
	Note          string
	CreatedAt     time.Time
}

func (DepositHistory) TableName() string { return "deposit_history" }

type WithdrawHistory struct {
	Id            int64 // snowflake id
	WalletId      string
	Currency      string
	Amount        decimal.Decimal
	BalanceBefore decimal.Decimal
	BalanceAfter  decimal.Decimal
	Note          string
	CreatedAt     time.Time
}

func (WithdrawHistory) TableName() string { return "withdraw_history" }

type TransferHistory struct {
	Id                    int64 // snowflake id
	FromWalletId          string
	ToWalletId            string
	Currency              string
	Amount                decimal.Decimal
	SenderBalanceBefore   decimal.Decimal
	SenderBalanceAfter    decimal.Decimal
	ReceiverBalanceBefore decimal.Decimal
	ReceiverBalanceAfter  decimal.Decimal
	Note                  string
	CreatedAt             time.Time
}

func (TransferHistory) TableName() string { return "transfer_history" }

// WalletBalanceHistory is one entry of a wallet's history, from any of the
// history tables (query result).
type WalletBalanceHistory struct {
	Id            uint64
	Direction     string // deposit, withdraw, transferOut, transferIn
	Currency      string
	Amount        decimal.Decimal
	BalanceBefore decimal.Decimal
	BalanceAfter  decimal.Decimal
	CreatedAt     time.Time
	Note          string
}

// AuditLog is one admin action. TargetId is a user id, or a wallet id for
// deposits. Detail is a JSON object with the action's parameters.
type AuditLog struct {
	Id        int64 `gorm:"<-:false"` // assigned by the database
	ActorId   string
	Action    string
	TargetId  string
	Detail    json.RawMessage
	CreatedAt time.Time `gorm:"<-:false"`
}

func (AuditLog) TableName() string { return "audit_log" }

// Deposit request statuses. Only a pending request can change, and only once.
const (
	DepositPending   = "pending"
	DepositApproved  = "approved"
	DepositRejected  = "rejected"
	DepositCancelled = "cancelled" // by the user, or when the user is deleted
)

// DepositRequest is a user's request for money, waiting for the admin.
type DepositRequest struct {
	Id               int64 // snowflake id
	UserId           string
	WalletId         string
	Currency         string
	Amount           decimal.Decimal
	Note             string
	Status           string
	ReviewedBy       *string
	ReviewNote       string
	ReviewedAt       *time.Time
	DepositHistoryId *int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (DepositRequest) TableName() string { return "deposit_request" }
