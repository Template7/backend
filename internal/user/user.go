package user

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/Template7/backend/internal/audit"
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
	"github.com/google/uuid"
)

// ErrAdminExists: CreateAdmin refused because the admin account exists.
var ErrAdminExists = errors.New("the admin account already exists")

func (s *service) CreateUser(ctx context.Context, actorId string, req *userV1.CreateUserRequest) (string, string, error) {
	userId, err := s.createAccount(ctx, actorId, req.Username, req.Password, req.Nickname, req.Email,
		authV1.Role_user, authV1.AccountStatus_initialized)
	if err != nil {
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

func (s *service) CreateAdmin(ctx context.Context, username, password string) (string, error) {
	if n := len(username); n < 3 || n > 64 {
		return "", t7Error.InvalidBody.WithDetail("username must be 3 to 64 characters")
	}
	if len(password) < 8 {
		return "", t7Error.InvalidBody.WithDetail("password must be at least 8 bytes")
	}
	exists, err := s.db.HasUserWithRole(ctx, authV1.Role_admin.String())
	if err != nil {
		return "", dbErr(err)
	}
	if exists {
		return "", ErrAdminExists
	}
	return s.createAccount(ctx, audit.SystemActor, username, password, "", "",
		authV1.Role_admin, authV1.AccountStatus_activated)
}

// createAccount creates the user with a default wallet and role, recorded in
// the audit log as done by actorId.
func (s *service) createAccount(ctx context.Context, actorId, username, password, nickname, email string, role authV1.Role, status authV1.AccountStatus) (string, error) {
	hash, err := auth.HashPassword(password)
	if errors.Is(err, auth.ErrPasswordTooLong) {
		return "", t7Error.InvalidBody.WithDetail(err.Error())
	}
	if err != nil {
		return "", t7Error.HashFail.WithDetail(err.Error())
	}

	userId := db.NewId()
	user := models.User{
		Id:       userId,
		Username: username,
		Password: hash,
		Info:     models.UserInfo{Nickname: nickname},
		Email:    email,
		Status:   status,
	}
	wallet := models.Wallet{Id: db.NewId(), UserId: userId}

	roleAdded := false
	err = s.db.Transaction(ctx, func(tx db.Client) error {
		if err := tx.CreateUser(ctx, user); err != nil {
			return err
		}
		if err := tx.CreateWallet(ctx, wallet, defaultCurrencies); err != nil {
			return err
		}
		detail := map[string]any{"username": username, "role": role.String()}
		if err := tx.CreateAuditLog(ctx, audit.Entry(actorId, audit.UserCreate, userId, detail)); err != nil {
			return err
		}
		// casbin writes on its own connection: last, so a failure rolls back the rest
		if err := s.auth.AddUserRole(ctx, userId, role); err != nil {
			return err
		}
		roleAdded = true
		return nil
	})
	if err != nil && roleAdded {
		// only the commit failed: the role names a user that doesn't exist
		if delErr := s.auth.DeleteUserRoles(ctx, userId); delErr != nil {
			s.log.WithContext(ctx).WithError(delErr).With("userId", userId).Error("fail to remove role of a user that wasn't created")
		}
	}
	if db.IsDuplicate(err) { // username is the only unique column a new user can clash on
		return "", t7Error.UserAlreadyExist
	}
	if err != nil {
		return "", txErr(err)
	}
	return userId, nil
}

func (s *service) ReissueActivationCode(ctx context.Context, actorId, userId string) (string, error) {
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
	if err := s.db.CreateAuditLog(ctx, audit.Entry(actorId, audit.UserActivationCode, userId, nil)); err != nil {
		// unrecorded, so not handed out; a retry replaces the stored code
		return "", dbErr(err)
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

func (s *service) ActivateUser(ctx context.Context, actorId, userId string, code string) error {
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

	err = s.db.Transaction(ctx, func(tx db.Client) error {
		if err := tx.SetUserStatus(ctx, userId, authV1.AccountStatus_activated); err != nil {
			return err
		}
		return tx.CreateAuditLog(ctx, audit.Entry(actorId, audit.UserActivate, userId, nil))
	})
	if err != nil {
		return txErr(err)
	}
	s.forgetStatus(ctx, userId)

	// one-time code; the account is already active, so only log a failure
	if err := s.cache.DeleteUserActivationCode(ctx, userId); err != nil {
		s.log.WithContext(ctx).WithError(err).With("userId", userId).Warn("fail to delete used activation code")
	}
	return nil
}

func (s *service) DeleteUser(ctx context.Context, actorId, userId string) error {
	// data first: if it fails, the account keeps working as before
	err := s.adminChange(ctx, actorId, userId, func(tx db.Client) error {
		u, err := tx.GetUserById(ctx, userId)
		if err != nil {
			return err
		}
		if err := tx.DeleteUser(ctx, userId); err != nil {
			return err
		}
		// the user row is gone; keep the name with the entry
		return tx.CreateAuditLog(ctx, audit.Entry(actorId, audit.UserDelete, userId, map[string]any{"username": u.Username}))
	})
	if err != nil {
		return err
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
