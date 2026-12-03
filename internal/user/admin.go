package user

import (
	"context"
	"errors"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
)

func (s *service) ChangePassword(ctx context.Context, userId, current, next, keepSid string) error {
	u, err := s.getUser(ctx, userId)
	if err != nil {
		return err
	}
	if !auth.CheckPassword(u.Password, current) {
		return t7Error.WrongPassword
	}
	if current == next {
		return t7Error.InvalidBody.WithDetail("new password must differ")
	}
	hash, err := auth.HashPassword(next)
	if errors.Is(err, auth.ErrPasswordTooLong) {
		return t7Error.InvalidBody.WithDetail(err.Error())
	}
	if err != nil {
		return t7Error.HashFail.WithDetail(err.Error())
	}
	if err := s.db.UpdateUserPassword(ctx, userId, hash); err != nil {
		return dbErr(err)
	}

	// whoever else holds a session (maybe the reason for the change) is logged out
	n, err := s.auth.LogoutAll(ctx, userId, keepSid)
	if err != nil {
		// the password changed; report the failure so the client can retry logout-all
		return err
	}
	s.log.WithContext(ctx).With("userId", userId).With("endedSessions", n).Info("password changed")
	return nil
}

func (s *service) SetStatus(ctx context.Context, actorId, userId string, status authV1.AccountStatus) error {
	if _, ok := authV1.AccountStatus_name[int32(status)]; !ok {
		return t7Error.InvalidBody.WithDetail("unknown status")
	}
	if err := s.checkAdminChange(ctx, actorId, userId, status == authV1.AccountStatus_blocked); err != nil {
		return err
	}
	if err := s.db.SetUserStatus(ctx, userId, status); err != nil {
		return dbErr(err)
	}
	s.forgetStatus(ctx, userId) // applies from the next request
	if status == authV1.AccountStatus_blocked {
		if _, err := s.auth.LogoutAll(ctx, userId, ""); err != nil {
			// the status check already stops every request; sessions just linger
			s.log.WithContext(ctx).WithError(err).With("userId", userId).Error("fail to end blocked user's sessions")
		}
	}
	return nil
}

func (s *service) SetRole(ctx context.Context, actorId, userId string, role authV1.Role) error {
	if _, err := s.getUser(ctx, userId); err != nil {
		return err
	}
	if err := s.checkAdminChange(ctx, actorId, userId, role != authV1.Role_admin); err != nil {
		return err
	}
	return s.auth.SetUserRole(ctx, userId, role)
}

// checkAdminChange guards admin actions on userId. Admins may not act on their
// own account, and an action that removes an admin (removesAdmin: block,
// delete, demote) is refused if userId is the last unblocked admin.
//
// Two admins removing each other at the same moment can both pass; the result
// is then no admin, fixable only in the database. That race is accepted.
func (s *service) checkAdminChange(ctx context.Context, actorId, userId string, removesAdmin bool) error {
	if actorId == userId {
		return t7Error.CannotChangeOwnAccount
	}
	if !db.IsId(userId) {
		return t7Error.UserNotfound
	}
	if !removesAdmin {
		return nil
	}
	admins, err := s.auth.UsersWithRole(ctx, authV1.Role_admin)
	if err != nil {
		return err
	}
	others := make([]string, 0, len(admins))
	isAdmin := false
	for _, id := range admins {
		if id == userId {
			isAdmin = true
		} else {
			others = append(others, id)
		}
	}
	if !isAdmin {
		return nil
	}
	n, err := s.db.CountUnblockedUsers(ctx, others)
	if err != nil {
		return dbErr(err)
	}
	if n == 0 {
		return t7Error.LastAdmin
	}
	return nil
}

// Account is one user as admins see it. Role is "none" if the user has no role.
type Account struct {
	UserId, Username, Role, Status, Nickname, Email string
	CreatedAt                                       time.Time
}

func (s *service) ListUsers(ctx context.Context, cursor string, limit int) ([]Account, string, error) {
	if cursor != "" && !db.IsId(cursor) {
		return nil, "", t7Error.InvalidBody.WithDetail("invalid cursor")
	}
	switch {
	case limit <= 0:
		limit = DefaultListLimit
	case limit > MaxListLimit:
		limit = MaxListLimit
	}
	rows, err := s.db.ListUsers(ctx, cursor, limit+1)
	if err != nil {
		return nil, "", dbErr(err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].Id
	}
	accounts := make([]Account, len(rows))
	for i, u := range rows {
		roleName := "none"
		role, err := s.auth.GetUserRole(ctx, u.Id)
		switch {
		case err == nil:
			roleName = role.String()
		case !isNoRole(err):
			return nil, "", err
		}
		accounts[i] = Account{
			UserId: u.Id, Username: u.Username, Role: roleName, Status: u.Status.String(),
			Nickname: u.Info.Nickname, Email: u.Email, CreatedAt: u.CreatedAt,
		}
	}
	return accounts, next, nil
}

func isNoRole(err error) bool {
	e, ok := t7Error.ToT7Error(err)
	return ok && e.Code == t7Error.UserHasNoRole.Code
}

func dbErr(err error) error {
	if db.IsNotFound(err) {
		return t7Error.UserNotfound
	}
	return t7Error.DbOperationFail.WithDetail(err.Error())
}
