// Package db is the storage layer: plain reads and writes, no business rules.
// Callers that need several writes to succeed together use Transaction.
package db

import (
	"context"
	"errors"
	"time"

	"github.com/Template7/backend/internal/models"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// ErrNotFound is returned when the requested row doesn't exist.
var ErrNotFound = gorm.ErrRecordNotFound

// ErrWalletNotEmpty: DeleteUser refused because a wallet still holds money.
var ErrWalletNotEmpty = errors.New("wallet not empty")

// IsNotFound reports whether err means the row doesn't exist.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsDuplicate reports whether err is a unique constraint violation.
func IsDuplicate(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}

// IsId reports whether s is a well-formed id (canonical UUID text). Check ids
// from requests before querying: the database rejects malformed UUIDs with an
// error rather than finding nothing.
func IsId(s string) bool {
	if len(s) != 36 {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}

// NewId returns a new id: a time-ordered UUID (v7), so rows ordered by id are
// in creation order.
func NewId() string {
	return uuid.Must(uuid.NewV7()).String()
}

type Client interface {
	UserRepo
	WalletRepo
	HistoryRepo
	IdempotencyRepo
	AuditRepo
	WalletRequestRepo
	DashboardRepo

	// Transaction runs fn in one DB transaction. The Client passed to fn uses that
	// transaction; returning an error from fn rolls everything back.
	Transaction(ctx context.Context, fn func(tx Client) error) error
	// Ping checks the connection (readiness).
	Ping(ctx context.Context) error
}

type UserRepo interface {
	CreateUser(ctx context.Context, data models.User) error
	GetUser(ctx context.Context, username string) (models.User, error)
	GetUserById(ctx context.Context, userId string) (models.User, error)
	UpdateUserInfo(ctx context.Context, userId string, info models.UserInfo) error
	SetUserStatus(ctx context.Context, userId string, status authV1.AccountStatus) error
	UpdateUserPassword(ctx context.Context, userId string, hash string) error
	// ListUsers returns up to limit users with id > afterId ("" for the first
	// page), ordered by id (creation order: ids are UUIDv7).
	ListUsers(ctx context.Context, afterId string, limit int) ([]models.User, error)
	// HasUserWithRole reports whether the stored RBAC rules give anyone role.
	HasUserWithRole(ctx context.Context, role string) (bool, error)
	// GetUserWithRole returns the first user the stored RBAC rules give role.
	GetUserWithRole(ctx context.Context, role string) (models.User, error)
	// DeleteUser removes the user with its wallets and balances, and cancels the
	// user's pending wallet requests; history is kept. It returns
	// ErrWalletNotEmpty, deleting nothing, if any balance isn't zero.
	DeleteUser(ctx context.Context, userId string) error
}

type WalletRepo interface {
	// CreateWallet creates the wallet with a zero balance for each currency.
	CreateWallet(ctx context.Context, wallet models.Wallet, currencies []string) error
	GetWallet(ctx context.Context, walletId string) (models.Wallet, error)
	GetUserWallets(ctx context.Context, userId string) ([]models.UserWalletBalance, error)
	GetWalletBalances(ctx context.Context, walletId string) ([]models.WalletBalance, error)
	// LockBalances reads the balances of the given wallets in one currency and locks
	// those rows until the transaction ends. Use inside Transaction.
	LockBalances(ctx context.Context, walletIds []string, currency string) (map[string]decimal.Decimal, error)
	// LockWalletOwnerStatus returns the status of the wallet owner's account and
	// share-locks that user row until the transaction ends, so the status can't
	// change meanwhile. Use inside Transaction.
	LockWalletOwnerStatus(ctx context.Context, walletId string) (authV1.AccountStatus, error)
	// AddBalance adds delta (may be negative) to one balance.
	AddBalance(ctx context.Context, walletId string, currency string, delta decimal.Decimal) error
}

type HistoryRepo interface {
	CreateDepositHistory(ctx context.Context, data models.DepositHistory) error
	CreateWithdrawHistory(ctx context.Context, data models.WithdrawHistory) error
	CreateTransferHistory(ctx context.Context, data models.TransferHistory) error
	GetWalletBalanceHistory(ctx context.Context, walletId string, f HistoryFilter) ([]models.WalletBalanceHistory, error)
}

type IdempotencyRepo interface {
	// ClaimIdempotencyKey records key for the user; use inside the operation's
	// Transaction. claimed is false if the key was already used, and storedHash is
	// then the hash of the request that used it.
	ClaimIdempotencyKey(ctx context.Context, userId, key, requestHash string) (claimed bool, storedHash string, err error)
	DeleteIdempotencyKeysBefore(ctx context.Context, t time.Time) (int64, error)
}

// AuditFilter selects one page of the audit log, newest first.
type AuditFilter struct {
	ActorId  string // empty: any
	TargetId string // empty: any
	BeforeId int64  // entries older than this id (0: from the newest)
	Limit    int    // must be > 0
}

type AuditRepo interface {
	CreateAuditLog(ctx context.Context, data models.AuditLog) error
	ListAuditLog(ctx context.Context, f AuditFilter) ([]models.AuditLog, error)
}

// WalletRequestFilter selects one page of one kind of request, newest first.
type WalletRequestFilter struct {
	Kind     string // deposit or withdraw
	UserId   string // empty: any
	Status   string // empty: any
	BeforeId int64  // requests older than this id (0: from the newest)
	Limit    int    // must be > 0
}

type WalletRequestRepo interface {
	CreateWalletRequest(ctx context.Context, data models.WalletRequest) error
	// LockWalletRequest reads the request and locks it until the transaction
	// ends. Use inside Transaction.
	LockWalletRequest(ctx context.Context, id int64) (models.WalletRequest, error)
	// FinishWalletRequest stores the review of a pending request (status,
	// reviewer, note, time, history id); ErrNotFound if it isn't pending.
	FinishWalletRequest(ctx context.Context, data models.WalletRequest) error
	ListWalletRequests(ctx context.Context, f WalletRequestFilter) ([]models.WalletRequest, error)
	CountPendingWalletRequests(ctx context.Context, userId, kind string) (int64, error)
}

// DashboardRepo reads the totals the admin dashboard shows. Accounts with the
// admin role are not counted as users.
type DashboardRepo interface {
	CountUsersByStatus(ctx context.Context) (map[authV1.AccountStatus]int64, error)
	// SumBalances totals every balance per currency; Count is the number of
	// non-zero balances.
	SumBalances(ctx context.Context) ([]models.CurrencyTotal, error)
	// SumPendingWalletRequests totals the pending requests of one kind per currency.
	SumPendingWalletRequests(ctx context.Context, kind string) ([]models.CurrencyTotal, error)
	// DailyFlows sums the history created in [from, to) per UTC day, kind and currency.
	DailyFlows(ctx context.Context, from, to time.Time) ([]models.DailyFlow, error)
	// DailyNewUsers counts the users created in [from, to) per UTC day.
	DailyNewUsers(ctx context.Context, from, to time.Time) ([]models.DailyCount, error)
}
