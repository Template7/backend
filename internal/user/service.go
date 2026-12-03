// Package user manages accounts: creation, activation, profile and deletion.
package user

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/currency"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
)

// statusCacheTtl bounds how long a status change made outside this service
// (e.g. directly in the DB) can go unnoticed; changes made here clear the cache.
const statusCacheTtl = 30 * time.Second

type Service interface {
	// CreateUser creates an initialized account with a default wallet and returns
	// its id and a one-time activation code. The code is empty if it couldn't be
	// stored; issue one with ReissueActivationCode.
	CreateUser(ctx context.Context, actorId string, req *userV1.CreateUserRequest) (userId string, activationCode string, err error)
	// ReissueActivationCode replaces the activation code of a not yet activated account.
	ReissueActivationCode(ctx context.Context, actorId, userId string) (string, error)
	// ActivateUser activates the account if code is its current activation code.
	ActivateUser(ctx context.Context, actorId, userId string, code string) error
	// DeleteUser removes the account (actorId is the admin doing it). It is
	// refused while the user's wallets hold money, for the admin's own account
	// and for the last active admin.
	DeleteUser(ctx context.Context, actorId, userId string) error

	GetInfo(ctx context.Context, userId string) (*userV1.UserInfoResponse, error)
	UpdateInfo(ctx context.Context, userId string, info models.UserInfo) error
	// GetStatus returns the current account status (cached briefly).
	GetStatus(ctx context.Context, userId string) (authV1.AccountStatus, error)

	// ChangePassword checks the current password, stores the new one and ends
	// every other session of the user (keepSid is the caller's session).
	ChangePassword(ctx context.Context, userId, current, next, keepSid string) error

	// admin; actorId is the admin making the change. Admins can't block, delete
	// or demote themselves, nor the last active admin, so the service can't end
	// up without one. Admin changes (and creation, activation and new activation
	// codes) are recorded in the audit log.

	// SetStatus changes the account status at once; blocking also ends all the
	// user's sessions.
	SetStatus(ctx context.Context, actorId, userId string, status authV1.AccountStatus) error
	// SetRole replaces the user's role; it applies from the next request.
	SetRole(ctx context.Context, actorId, userId string, role authV1.Role) error
	// ListUsers returns one page of users ordered by id; next is the cursor for
	// the following page, empty on the last.
	ListUsers(ctx context.Context, cursor string, limit int) (users []Account, next string, err error)
}

// defaultCurrencies get a zero balance in every new wallet.
var defaultCurrencies = currency.Names()

type service struct {
	auth  auth.Auth
	db    db.Client
	cache cache.Interface
	log   *logger.Logger
}

func New(authSvc auth.Auth, db db.Client, cache cache.Interface, log *logger.Logger) Service {
	return &service{
		auth:  authSvc,
		db:    db,
		cache: cache,
		log:   log.WithService("user"),
	}
}
