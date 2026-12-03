package user

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
	"github.com/google/uuid"
)

func (s *service) CreateUser(ctx context.Context, req *userV1.CreateUserRequest) (string, string, error) {
	hash, err := auth.HashPassword(req.Password)
	if errors.Is(err, auth.ErrPasswordTooLong) {
		return "", "", t7Error.InvalidBody.WithDetail(err.Error())
	}
	if err != nil {
		return "", "", t7Error.HashFail.WithDetail(err.Error())
	}

	userId := db.NewId()
	user := models.User{
		Id:       userId,
		Username: req.Username,
		Password: hash,
		Info:     models.UserInfo{Nickname: req.Nickname},
		Email:    req.Email,
		Status:   authV1.AccountStatus_initialized,
	}
	wallet := models.Wallet{Id: db.NewId(), UserId: userId}

	err = s.db.Transaction(ctx, func(tx db.Client) error {
		if err := tx.CreateUser(ctx, user); err != nil {
			return err
		}
		return tx.CreateWallet(ctx, wallet, defaultCurrencies)
	})
	if db.IsDuplicate(err) { // username is the only unique column a new user can clash on
		return "", "", t7Error.UserAlreadyExist
	}
	if err != nil {
		return "", "", t7Error.DbOperationFail.WithDetail(err.Error())
	}

	// the role lives in casbin, outside the transaction: undo the user if it fails
	if err := s.auth.AddUserRole(ctx, userId, req.Role); err != nil {
		if delErr := s.db.DeleteUser(ctx, userId); delErr != nil {
			s.log.WithContext(ctx).WithError(delErr).With("userId", userId).Error("fail to roll back user after role error")
		}
		return "", "", err
	}

	code, err := s.newActivationCode(ctx, userId)
	if err != nil {
		// the account exists and is usable once activated; don't report it as failed
		s.log.WithContext(ctx).WithError(err).With("userId", userId).Error("user created without an activation code; reissue one")
		return userId, "", nil
	}
	return userId, code, nil
}

func (s *service) ReissueActivationCode(ctx context.Context, userId string) (string, error) {
	u, err := s.getUser(ctx, userId)
	if err != nil {
		return "", err
	}
	if u.Status != authV1.AccountStatus_initialized {
		return "", t7Error.InvalidBody.WithDetail("account is not waiting for activation")
	}
	code, err := s.newActivationCode(ctx, userId)
	if err != nil {
		return "", t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	return code, nil
}

func (s *service) newActivationCode(ctx context.Context, userId string) (string, error) {
	code := uuid.NewString()
	if err := s.cache.SetUserActivationCode(ctx, userId, code); err != nil {
		return "", err
	}
	return code, nil
}

func (s *service) ActivateUser(ctx context.Context, userId string, code string) error {
	if !db.IsId(userId) {
		return t7Error.UserNotfound
	}
	stored, err := s.cache.GetUserActivationCode(ctx, userId)
	if cache.IsMiss(err) {
		return t7Error.IncorrectVerifyCode.WithDetail("no activation code or expired")
	}
	if err != nil {
		return t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	if code == "" || subtle.ConstantTimeCompare([]byte(stored), []byte(code)) != 1 {
		return t7Error.IncorrectVerifyCode
	}

	if err := s.db.SetUserStatus(ctx, userId, authV1.AccountStatus_activated); err != nil {
		if db.IsNotFound(err) {
			return t7Error.UserNotfound
		}
		return t7Error.DbOperationFail.WithDetail(err.Error())
	}
	s.forgetStatus(ctx, userId)

	// one-time code; the account is already active, so only log a failure
	if err := s.cache.DeleteUserActivationCode(ctx, userId); err != nil {
		s.log.WithContext(ctx).WithError(err).With("userId", userId).Warn("fail to delete used activation code")
	}
	return nil
}

func (s *service) DeleteUser(ctx context.Context, actorId, userId string) error {
	if err := s.checkAdminChange(ctx, actorId, userId, true); err != nil {
		return err
	}
	// data first: if it fails, the account keeps working as before
	if err := s.db.DeleteUser(ctx, userId); err != nil {
		if errors.Is(err, db.ErrWalletNotEmpty) {
			return t7Error.WalletNotEmpty
		}
		return dbErr(err)
	}
	s.forgetStatus(ctx, userId)

	// the user row is gone, so leftovers can't be used; only log failures
	log := s.log.WithContext(ctx).With("userId", userId)
	if err := s.auth.DeleteUserRoles(ctx, userId); err != nil {
		log.WithError(err).Error("fail to delete user roles")
	}
	if err := s.cache.DeleteUserActivationCode(ctx, userId); err != nil {
		log.WithError(err).Warn("fail to delete activation code")
	}
	if _, err := s.auth.LogoutAll(ctx, userId, ""); err != nil {
		log.WithError(err).Warn("fail to end deleted user's sessions")
	}
	return nil
}

func (s *service) GetInfo(ctx context.Context, userId string) (*userV1.UserInfoResponse, error) {
	data, err := s.getUser(ctx, userId)
	if err != nil {
		return nil, err
	}
	role, err := s.auth.GetUserRole(ctx, userId)
	if err != nil {
		return nil, err
	}

	return &userV1.UserInfoResponse{
		UserId:   data.Id,
		Role:     role,
		Status:   data.Status,
		Nickname: data.Info.Nickname,
		Email:    data.Email,
	}, nil
}

func (s *service) UpdateInfo(ctx context.Context, userId string, info models.UserInfo) error {
	if err := s.db.UpdateUserInfo(ctx, userId, info); err != nil {
		if db.IsNotFound(err) {
			return t7Error.UserNotfound
		}
		return t7Error.DbOperationFail.WithDetail(err.Error())
	}
	return nil
}

// GetStatus is called on every authenticated request, so the status is cached
// for statusCacheTtl. Changes made by this service clear the cache. If the cache
// is down, the DB is read every time.
func (s *service) GetStatus(ctx context.Context, userId string) (authV1.AccountStatus, error) {
	if st, err := s.cache.GetUserStatus(ctx, userId); err == nil {
		return authV1.AccountStatus(st), nil
	} else if !cache.IsMiss(err) {
		s.log.WithContext(ctx).WithError(err).Warn("fail to read cached user status")
	}

	data, err := s.getUser(ctx, userId)
	if err != nil {
		return 0, err
	}
	if err := s.cache.SetUserStatus(ctx, userId, int32(data.Status), statusCacheTtl); err != nil {
		s.log.WithContext(ctx).WithError(err).Warn("fail to cache user status")
	}
	return data.Status, nil
}

func (s *service) forgetStatus(ctx context.Context, userId string) {
	if err := s.cache.DeleteUserStatus(ctx, userId); err != nil {
		s.log.WithContext(ctx).WithError(err).With("userId", userId).
			Error("fail to clear cached user status; old status stays visible until it expires")
	}
}

func (s *service) getUser(ctx context.Context, userId string) (models.User, error) {
	if !db.IsId(userId) {
		return models.User{}, t7Error.UserNotfound
	}
	data, err := s.db.GetUserById(ctx, userId)
	if db.IsNotFound(err) {
		return models.User{}, t7Error.UserNotfound
	}
	if err != nil {
		return models.User{}, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	return data, nil
}
