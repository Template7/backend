package auth

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

func (s *service) GetUserRole(ctx context.Context, userId string) (authV1.Role, error) {
	roles, err := s.core.GetRolesForUser(userId)
	if err != nil {
		return 0, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	if len(roles) == 0 && s.reloadPolicies(ctx) {
		// the role may have been added on another instance and its notice missed
		if roles, err = s.core.GetRolesForUser(userId); err != nil {
			return 0, t7Error.DbOperationFail.WithDetail(err.Error())
		}
	}
	if len(roles) == 0 {
		return 0, t7Error.UserHasNoRole
	}
	if len(roles) > 1 {
		s.log.WithContext(ctx).With("userId", userId).With("roles", roles).Warn("user has multiple roles, using the first")
	}

	role, ok := authV1.Role_value[roles[0]]
	if !ok {
		return 0, t7Error.UserHasNoRole.WithDetail("unknown role " + roles[0])
	}
	return authV1.Role(role), nil
}

// reloadPolicies reloads from the DB unless that happened within
// policyReloadInterval; it reports whether it reloaded.
func (s *service) reloadPolicies(ctx context.Context) bool {
	now := time.Now().UnixNano()
	last := s.lastReload.Load()
	if now-last < int64(policyReloadInterval) || !s.lastReload.CompareAndSwap(last, now) {
		return false
	}
	if err := s.core.LoadPolicy(); err != nil {
		s.log.WithContext(ctx).WithError(err).Error("fail to reload policies")
		return false
	}
	return true
}

func (s *service) AddUserRole(_ context.Context, userId string, role authV1.Role) error {
	if _, err := s.core.AddRoleForUser(userId, role.String()); err != nil {
		return t7Error.DbOperationFail.WithDetail(err.Error())
	}
	return nil
}

func (s *service) SetUserRole(ctx context.Context, userId string, role authV1.Role) error {
	if err := s.DeleteUserRoles(ctx, userId); err != nil {
		return err
	}
	return s.AddUserRole(ctx, userId, role)
}

func (s *service) DeleteUserRoles(_ context.Context, userId string) error {
	if _, err := s.core.DeleteRolesForUser(userId); err != nil {
		return t7Error.DbOperationFail.WithDetail(err.Error())
	}
	return nil
}

func (s *service) UsersWithRole(_ context.Context, role authV1.Role) ([]string, error) {
	ids, err := s.core.GetUsersForRole(role.String())
	if err != nil {
		return nil, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	return ids, nil
}
