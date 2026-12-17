// Package auth handles credentials, tokens, roles and permissions.
// User accounts themselves are managed by the user package.
package auth

import (
	"context"
	"time"

	v1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

const (
	defaultAccessTokenTtl  = 10 * time.Minute
	defaultRefreshTokenTtl = 7 * 24 * time.Hour
	defaultMaxSessionAge   = 30 * 24 * time.Hour
)

type Auth interface {
	// Login checks a user's credentials, starts a session and returns its tokens.
	// The admin is refused: it signs in with LoginAdminWithGoogle only.
	// Failed attempts are limited per username and per clientIp (may be empty).
	Login(ctx context.Context, username string, password string, clientIp string) (Tokens, error)
	// LoginAdminWithGoogle starts a session for the admin account, given a Google ID
	// token for one of the emails in auth.google.adminEmails. Each token works once.
	LoginAdminWithGoogle(ctx context.Context, idToken string) (Tokens, error)
	// GoogleClientId is the OAuth client to request that ID token for; empty when
	// Google sign-in isn't configured.
	GoogleClientId() string
	// Refresh exchanges a refresh token for a new pair (the old one stops working).
	Refresh(ctx context.Context, refreshToken string) (Tokens, error)
	// Logout ends the session the token belongs to.
	Logout(ctx context.Context, claims *UserTokenClaims) error
	// LogoutAll ends every session of the user except keepSid (may be empty).
	LogoutAll(ctx context.Context, userId string, keepSid string) (int, error)

	// ParseToken verifies an access token's signature and expiry (no Redis lookup).
	ParseToken(ctx context.Context, token string) (*UserTokenClaims, error)
	// CheckSession fails if the token's session has ended (one Redis lookup);
	// used by sensitive routes.
	CheckSession(ctx context.Context, claims *UserTokenClaims) error
	// CheckPermission reports whether role sub may do act on obj (path, method).
	CheckPermission(ctx context.Context, sub, obj, act string) bool

	GetUserRole(ctx context.Context, userId string) (v1.Role, error)
	AddUserRole(ctx context.Context, userId string, role v1.Role) error
	DeleteUserRoles(ctx context.Context, userId string) error

	// SyncRolePolicies makes the stored RBAC policies of role exactly rules.
	SyncRolePolicies(ctx context.Context, role v1.Role, rules []Rule) error
}
