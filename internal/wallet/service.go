// Package wallet holds the money rules: ownership, amounts, balances and history.
// Every call takes the caller's user id and only works on wallets that user owns
// (transfers may send to the wallet of any activated account). Users can't add
// or take out money themselves: they ask, and the admin approves.
package wallet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/Template7/backend/internal/audit"

	"github.com/Template7/backend/internal/currency"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	v1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/shopspring/decimal"
)

// MoneyRequest is one deposit, transfer, or request for a deposit or withdrawal.
type MoneyRequest struct {
	// UserId is the caller. For requests and transfers they must own WalletId;
	// direct deposits are made by the admin into any wallet.
	UserId     string
	WalletId   string // the wallet to change (transfers: the sender)
	ToWalletId string // transfers only: the receiver; its owner must be activated
	Currency   v1.Currency
	Amount     string // decimal, e.g. "12.34"; see currency.ParseAmount
	Note       string

	// IdempotencyKey is optional. A request repeated with the same key is carried
	// out only once; the repeat succeeds without changing anything. Reusing a key
	// for a different request is an error.
	IdempotencyKey string
}

type Service interface {
	GetUserWallets(ctx context.Context, userId string) ([]*v1.Wallet, error)
	GetWallet(ctx context.Context, userId string, walletId string) (*v1.Wallet, error)

	// Deposit adds money to any wallet at once. Only admins may call it (the
	// route is under /admin); the wallet's owner is not checked.
	Deposit(ctx context.Context, req MoneyRequest) error

	// Request asks for a deposit into, or a withdrawal from, one of the
	// caller's wallets (kind: models.RequestDeposit or RequestWithdraw); nothing
	// moves until the admin approves it. A withdrawal over the current balance
	// is refused at once.
	Request(ctx context.Context, kind string, req MoneyRequest) (WalletRequest, error)
	// CancelRequest withdraws one of the caller's pending requests.
	CancelRequest(ctx context.Context, kind, userId, id string) (WalletRequest, error)
	// ApproveRequest moves the requested money (admin). The balance (or its
	// limit) is checked now; if it refuses, the request stays pending.
	ApproveRequest(ctx context.Context, kind, adminId, id string) (WalletRequest, error)
	// RejectRequest refuses a pending request with a reason (admin).
	RejectRequest(ctx context.Context, kind, adminId, id, reason string) (WalletRequest, error)
	// ListRequests returns one page of requests of one kind, newest first.
	// Users pass their own id in the query; the admin may leave it empty.
	ListRequests(ctx context.Context, q RequestQuery) (RequestPage, error)
	// Transfer moves money from one of the caller's wallets to any other wallet.
	Transfer(ctx context.Context, req MoneyRequest) error

	// GetBalanceHistory returns one page of the wallet's history, oldest first.
	GetBalanceHistory(ctx context.Context, userId string, walletId string, q HistoryQuery) (HistoryPage, error)
	// GetAnyBalanceHistory is GetBalanceHistory for any wallet. Only admins may
	// call it (the route is under /admin); the wallet's owner is not checked.
	GetAnyBalanceHistory(ctx context.Context, walletId string, q HistoryQuery) (HistoryPage, error)
}

type service struct {
	db  db.Client
	ids *idgen.Generator
	log *logger.Logger
}

func New(db db.Client, ids *idgen.Generator, log *logger.Logger) Service {
	return &service{
		db:  db,
		ids: ids,
		log: log.WithService("wallet"),
	}
}

func (s *service) GetUserWallets(ctx context.Context, userId string) ([]*v1.Wallet, error) {
	rows, err := s.db.GetUserWallets(ctx, userId)
	if err != nil {
		return nil, dbError(err)
	}

	// rows are ordered by wallet id, so balances of one wallet are adjacent
	var data []*v1.Wallet
	for _, r := range rows {
		if len(data) == 0 || data[len(data)-1].Id != r.WalletId {
			data = append(data, &v1.Wallet{Id: r.WalletId})
		}
		w := data[len(data)-1]
		w.Balances = append(w.Balances, toBalance(r.Currency, r.Amount))
	}
	return data, nil
}

func (s *service) GetWallet(ctx context.Context, userId string, walletId string) (*v1.Wallet, error) {
	if err := s.checkOwner(ctx, userId, walletId); err != nil {
		return nil, err
	}
	rows, err := s.db.GetWalletBalances(ctx, walletId)
	if err != nil {
		return nil, dbError(err)
	}

	w := &v1.Wallet{Id: walletId}
	for _, r := range rows {
		w.Balances = append(w.Balances, toBalance(r.Currency, r.Amount))
	}
	return w, nil
}

func (s *service) Deposit(ctx context.Context, req MoneyRequest) error {
	m, err := newMoney(req.Currency, req.Amount)
	if err != nil {
		return err
	}
	if !db.IsId(req.WalletId) {
		return t7Error.WalletNotFound
	}
	return s.inTx(ctx, req, "deposit", m, func(tx db.Client) error {
		_, err := s.deposit(ctx, tx, req.UserId, req.WalletId, m, req.Note, nil)
		return err
	})
}

// deposit adds m to the wallet inside tx, with its history row and an audit
// entry by actorId (extra goes into the entry's detail). It returns the
// history id.
func (s *service) deposit(ctx context.Context, tx db.Client, actorId, walletId string, m models.Money, note string, extra map[string]any) (int64, error) {
	before, err := lockOne(ctx, tx, walletId, m.Currency)
	if err != nil {
		return 0, err
	}
	if before.Add(m.Amount).GreaterThan(currency.MaxBalance) {
		return 0, t7Error.BalanceLimitExceeded
	}
	if err := tx.AddBalance(ctx, walletId, m.Currency, m.Amount); err != nil {
		return 0, err
	}
	historyId := s.ids.Next()
	detail := map[string]any{
		"currency": m.Currency, "amount": m.Amount.String(), "historyId": strconv.FormatInt(historyId, 10),
	}
	for k, v := range extra {
		detail[k] = v
	}
	if err := tx.CreateAuditLog(ctx, audit.Entry(actorId, audit.WalletDeposit, walletId, detail)); err != nil {
		return 0, err
	}
	err = tx.CreateDepositHistory(ctx, models.DepositHistory{
		Id:            historyId,
		WalletId:      walletId,
		Currency:      m.Currency,
		Amount:        m.Amount,
		BalanceBefore: before,
		BalanceAfter:  before.Add(m.Amount),
		Note:          note,
	})
	return historyId, err
}

// withdraw takes m from the wallet inside tx, with its history row and an
// audit entry by actorId (extra goes into the entry's detail). It returns the
// history id.
func (s *service) withdraw(ctx context.Context, tx db.Client, actorId, walletId string, m models.Money, note string, extra map[string]any) (int64, error) {
	before, err := lockOne(ctx, tx, walletId, m.Currency)
	if err != nil {
		return 0, err
	}
	if before.LessThan(m.Amount) {
		return 0, t7Error.InsufficientBalance
	}
	if err := tx.AddBalance(ctx, walletId, m.Currency, m.Amount.Neg()); err != nil {
		return 0, err
	}
	historyId := s.ids.Next()
	detail := map[string]any{
		"currency": m.Currency, "amount": m.Amount.String(), "historyId": strconv.FormatInt(historyId, 10),
	}
	for k, v := range extra {
		detail[k] = v
	}
	if err := tx.CreateAuditLog(ctx, audit.Entry(actorId, audit.WalletWithdraw, walletId, detail)); err != nil {
		return 0, err
	}
	err = tx.CreateWithdrawHistory(ctx, models.WithdrawHistory{
		Id:            historyId,
		WalletId:      walletId,
		Currency:      m.Currency,
		Amount:        m.Amount,
		BalanceBefore: before,
		BalanceAfter:  before.Sub(m.Amount),
		Note:          note,
	})
	return historyId, err
}

func (s *service) Transfer(ctx context.Context, req MoneyRequest) error {
	from, to := req.WalletId, req.ToWalletId
	if from == to {
		return t7Error.InvalidBody.WithDetail("fromWalletId and toWalletId must differ")
	}
	m, err := newMoney(req.Currency, req.Amount)
	if err != nil {
		return err
	}
	if err := s.checkOwner(ctx, req.UserId, from); err != nil {
		return err
	}
	if !db.IsId(to) {
		return t7Error.ReceiverWalletNotFound
	}

	return s.inTx(ctx, req, "transfer", m, func(tx db.Client) error {
		bls, err := tx.LockBalances(ctx, []string{from, to}, m.Currency)
		if err != nil {
			return err
		}
		senderBefore, ok := bls[from]
		if !ok {
			return t7Error.WalletNotFound
		}
		receiverBefore, ok := bls[to]
		if !ok {
			return t7Error.ReceiverWalletNotFound
		}
		if senderBefore.LessThan(m.Amount) {
			return t7Error.InsufficientBalance
		}
		// share-locked: the receiver can't be blocked until this transfer commits
		status, err := tx.LockWalletOwnerStatus(ctx, to)
		if db.IsNotFound(err) {
			return t7Error.ReceiverWalletNotFound
		}
		if err != nil {
			return err
		}
		if status != authV1.AccountStatus_activated {
			return t7Error.ReceiverNotActive
		}
		if receiverBefore.Add(m.Amount).GreaterThan(currency.MaxBalance) {
			return t7Error.BalanceLimitExceeded.WithDetail("receiver's balance")
		}

		if err := tx.AddBalance(ctx, from, m.Currency, m.Amount.Neg()); err != nil {
			return err
		}
		if err := tx.AddBalance(ctx, to, m.Currency, m.Amount); err != nil {
			return err
		}
		return tx.CreateTransferHistory(ctx, models.TransferHistory{
			Id:                    s.ids.Next(),
			FromWalletId:          from,
			ToWalletId:            to,
			Currency:              m.Currency,
			Amount:                m.Amount,
			SenderBalanceBefore:   senderBefore,
			SenderBalanceAfter:    senderBefore.Sub(m.Amount),
			ReceiverBalanceBefore: receiverBefore,
			ReceiverBalanceAfter:  receiverBefore.Add(m.Amount),
			Note:                  req.Note,
		})
	})
}

// checkOwner returns WalletNotFound unless walletId exists and belongs to userId,
// so a wallet someone else owns looks the same as one that doesn't exist.
func (s *service) checkOwner(ctx context.Context, userId string, walletId string) error {
	if userId == "" || !db.IsId(walletId) {
		return t7Error.WalletNotFound
	}
	w, err := s.db.GetWallet(ctx, walletId)
	if db.IsNotFound(err) {
		return t7Error.WalletNotFound
	}
	if err != nil {
		return dbError(err)
	}
	if w.UserId != userId {
		return t7Error.WalletNotFound
	}
	return nil
}

// errAlreadyDone ends a transaction whose idempotency key was already used for
// the same request: nothing is changed and the caller gets success.
var errAlreadyDone = t7Error.Unknown.WithDetail("idempotent replay")

// inTx runs fn in a transaction, first claiming the request's idempotency key
// (if any) in the same transaction, and turns storage errors into t7Errors.
func (s *service) inTx(ctx context.Context, req MoneyRequest, op string, m models.Money, fn func(tx db.Client) error) error {
	err := s.db.Transaction(ctx, func(tx db.Client) error {
		if req.IdempotencyKey != "" {
			hash := requestHash(op, req, m)
			claimed, stored, err := tx.ClaimIdempotencyKey(ctx, req.UserId, req.IdempotencyKey, hash)
			if err != nil {
				return err
			}
			if !claimed {
				if stored != hash {
					return t7Error.IdempotencyKeyReused
				}
				return errAlreadyDone
			}
		}
		return fn(tx)
	})
	if err == errAlreadyDone {
		s.log.WithContext(ctx).With("idempotencyKey", req.IdempotencyKey).Info("repeated request, not carried out again")
		return nil
	}
	if err != nil {
		return dbError(err)
	}
	return nil
}

// requestHash identifies what a request does, so a reused key can be told apart
// from a retry.
func requestHash(op string, req MoneyRequest, m models.Money) string {
	h := sha256.Sum256([]byte(strings.Join([]string{
		op, req.WalletId, req.ToWalletId, m.Currency, m.Amount.String(), req.Note,
	}, "\x00")))
	return hex.EncodeToString(h[:])
}

func lockOne(ctx context.Context, tx db.Client, walletId string, currency string) (decimal.Decimal, error) {
	bls, err := tx.LockBalances(ctx, []string{walletId}, currency)
	if err != nil {
		return decimal.Zero, err
	}
	b, ok := bls[walletId]
	if !ok {
		return decimal.Zero, t7Error.WalletNotFound.WithDetail("no " + currency + " balance")
	}
	return b, nil
}

// newMoney validates the currency and amount.
func newMoney(c v1.Currency, amount string) (models.Money, error) {
	if _, ok := v1.Currency_name[int32(c)]; !ok {
		return models.Money{}, t7Error.InvalidBody.WithDetail("unsupported currency")
	}
	d, err := currency.ParseAmount(c, amount)
	if err != nil {
		return models.Money{}, t7Error.InvalidBody.WithDetail(err.Error())
	}
	return models.Money{Currency: c.String(), Amount: d}, nil
}

// dbError keeps t7Errors (business errors returned inside a transaction) and
// wraps anything else as a DB failure.
func dbError(err error) error {
	if _, ok := t7Error.ToT7Error(err); ok {
		return err
	}
	if db.IsNotFound(err) {
		return t7Error.WalletNotFound
	}
	return t7Error.DbOperationFail.WithDetail(err.Error())
}

func toBalance(currency string, amount decimal.Decimal) *v1.Balance {
	return &v1.Balance{
		Currency: v1.Currency(v1.Currency_value[currency]),
		Amount:   amount.String(),
	}
}
