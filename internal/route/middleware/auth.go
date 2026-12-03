package middleware

import (
	"strings"

	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/gin-gonic/gin"
)

// Permission checks the caller's role against the RBAC policy for this path.
func (m *Controller) Permission(c *gin.Context) {
	role, ok := currentRole(c)
	if !ok {
		response.Error(c, t7Error.InvalidToken.WithDetail("no role in context"))
		return
	}
	if !m.authSvc.CheckPermission(c.Request.Context(), role, c.Request.URL.Path, c.Request.Method) {
		response.Error(c, t7Error.Forbidden)
		return
	}
	c.Next()
}

// AuthToken validates the bearer token and puts the user id, the current role,
// the current account status and the token claims on the context.
func (m *Controller) AuthToken(c *gin.Context) {
	token := bearerToken(c.GetHeader("Authorization"))
	if token == "" {
		response.Error(c, t7Error.InvalidToken.WithDetail(`missing "Authorization: Bearer <token>"`))
		return
	}
	ctx := c.Request.Context()
	claims, err := m.authSvc.ParseToken(ctx, token)
	if err != nil {
		response.Error(c, err)
		return
	}

	// status and role can change after the token was issued (activated, blocked,
	// deleted, role changed), so read the current values instead of the claims
	status, err := m.userSvc.GetStatus(ctx, claims.UserId)
	if err != nil {
		if t7Err, ok := t7Error.ToT7Error(err); ok && t7Err.Code == t7Error.UserNotfound.Code {
			err = t7Error.InvalidToken.WithDetail("user not found")
		}
		response.Error(c, err)
		return
	}
	if status == authV1.AccountStatus_blocked {
		response.Error(c, t7Error.BlockedAccount)
		return
	}
	role, err := m.authSvc.GetUserRole(ctx, claims.UserId)
	if err != nil {
		response.Error(c, err)
		return
	}

	c.Set(UserId, claims.UserId)
	c.Set(Role, role.String())
	c.Set(Status, int(status))
	c.Set(Claims, claims)
	c.Next()
}

// ActiveSession refuses access tokens whose session was logged out. Use it after
// AuthToken on sensitive routes (money, admin); other routes accept a valid access
// token until it expires, without a Redis lookup.
func (m *Controller) ActiveSession(c *gin.Context) {
	claims, ok := CurrentClaims(c)
	if !ok {
		response.Error(c, t7Error.InvalidToken.WithDetail("no claims in context"))
		return
	}
	if err := m.authSvc.CheckSession(c.Request.Context(), claims); err != nil {
		response.Error(c, err)
		return
	}
	c.Next()
}

// bearerToken returns the token of an "Authorization: Bearer <token>" header
// (scheme in any case, RFC 6750); anything else yields "".
func bearerToken(header string) string {
	header = strings.TrimSpace(header)
	if len(header) > 7 && strings.EqualFold(header[:7], "bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return ""
}

// CheckAccountStatusActivated allows only activated accounts.
func (m *Controller) CheckAccountStatusActivated(c *gin.Context) {
	m.requireStatus(c, func(s int) bool { return s == int(authV1.AccountStatus_activated) })
}

// CheckAccountStatusInitialized allows initialized and activated accounts.
func (m *Controller) CheckAccountStatusInitialized(c *gin.Context) {
	m.requireStatus(c, func(s int) bool {
		return s == int(authV1.AccountStatus_initialized) || s == int(authV1.AccountStatus_activated)
	})
}

func (m *Controller) requireStatus(c *gin.Context, allowed func(int) bool) {
	status, ok := currentStatus(c)
	if !ok {
		response.Error(c, t7Error.InvalidToken.WithDetail("no account status in context"))
		return
	}
	if !allowed(status) {
		response.Error(c, t7Error.AccountNotActivated)
		return
	}
	c.Next()
}
