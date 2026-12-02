// Package user manages accounts: creation, activation, profile and deletion.
package user

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/currency"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/common/logger"
	"github.com/Template7/common/models"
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
	CreateUser(ctx context.Context, req *userV1.CreateUserRequest) (userId string, activationCode string, err error)
	// ReissueActivationCode replaces the activation code of a not yet activated account.
	ReissueActivationCode(ctx context.Context, userId string) (string, error)
	// ActivateUser activates the account if code is its current activation code.
	ActivateUser(ctx context.Context, userId string, code string) error
	DeleteUser(ctx context.Context, userId string) error

	GetInfo(ctx context.Context, userId string) (*userV1.UserInfoResponse, error)
	UpdateInfo(ctx context.Context, userId string, info models.UserInfo) error
	// GetStatus returns the current account status (cached briefly).
	GetStatus(ctx context.Context, userId string) (authV1.AccountStatus, error)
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
