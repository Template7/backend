package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	v1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Token flow
//
//   - Login creates a session (sid) in Redis and returns a short-lived access
//     token (JWT with jti and sid) and a refresh token "<sid>.<secret>".
//   - Most routes only verify the access token's signature and expiry: no Redis
//     lookup. A logged-out access token keeps working on them until it expires
//     (accessTokenTtl, 10 minutes by default).
//   - Sensitive routes also call CheckSession, so a logged-out session can't move
//     money or use admin routes even with an unexpired access token.
//   - Refresh rotates: each refresh token works once and returns a new pair. A
//     replayed (already rotated) refresh token ends the session, since it means
//     the token was copied.
//   - Logout deletes the session: its refresh token stops working at once, its
//     access tokens on sensitive routes at once and elsewhere at expiry.

// Tokens is what login and refresh return.
type Tokens struct {
	AccessToken      string
	AccessExpiresIn  time.Duration
	RefreshToken     string
	RefreshExpiresIn time.Duration
}

// ParseToken verifies the access token's signature and expiry. It does not look
// at the session; see CheckSession.
func (s *service) ParseToken(_ context.Context, token string) (*UserTokenClaims, error) {
	tk, err := jwt.ParseWithClaims(token, &UserTokenClaims{}, func(token *jwt.Token) (interface{}, error) {
		return s.jwtSecret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, t7Error.InvalidToken.WithDetail(err.Error())
	}

	claims, ok := tk.Claims.(*UserTokenClaims)
	if !ok {
		return nil, t7Error.TokenAssertionFail
	}
	return claims, nil
}

// CheckSession reports SessionEnded if the token's session was logged out or
// expired. It costs one Redis lookup; if Redis is down it fails closed.
func (s *service) CheckSession(ctx context.Context, claims *UserTokenClaims) error {
	if claims.Sid == "" {
		return t7Error.SessionEnded.WithDetail("token has no session")
	}
	ok, err := s.cache.SessionExists(ctx, claims.Sid)
	if err != nil {
		return t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	if !ok {
		return t7Error.SessionEnded
	}
	return nil
}

// startSession creates a session for the user and returns its first token pair.
func (s *service) startSession(ctx context.Context, userId string, role v1.Role, status v1.AccountStatus) (Tokens, error) {
	sid := uuid.NewString()
	secret, hash, err := newRefreshSecret()
	if err != nil {
		return Tokens{}, err
	}
	if err := s.cache.CreateSession(ctx, sid, userId, hash, s.ttl.refresh); err != nil {
		return Tokens{}, t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	return s.tokens(sid, secret, userId, role, status)
}

// Refresh exchanges a refresh token for a new pair. The user must still exist and
// not be blocked; the new access token carries the current role.
func (s *service) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	sid, secret, ok := strings.Cut(refreshToken, ".")
	if !ok || sid == "" || secret == "" {
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("malformed")
	}
	newSecret, newHash, err := newRefreshSecret()
	if err != nil {
		return Tokens{}, err
	}

	userId, err := s.cache.RotateSession(ctx, sid, hashSecret(secret), newHash, s.ttl.refresh)
	switch {
	case errors.Is(err, cache.ErrRefreshReused):
		s.log.WithContext(ctx).With("sid", sid).Warn("refresh token replayed, session ended")
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("reused; session ended")
	case errors.Is(err, cache.ErrSessionNotFound):
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("no session")
	case err != nil:
		return Tokens{}, t7Error.RedisOperationFail.WithDetail(err.Error())
	}

	// the account may have been deleted or blocked since login
	user, err := s.db.GetUserById(ctx, userId)
	if db.IsNotFound(err) || (err == nil && user.Status == v1.AccountStatus_blocked) {
		s.endSession(ctx, sid)
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("user deleted or blocked")
	}
	if err != nil {
		return Tokens{}, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	role, err := s.GetUserRole(ctx, userId)
	if err != nil {
		return Tokens{}, err
	}
	return s.tokens(sid, newSecret, userId, role, user.Status)
}

// Logout ends the token's session.
func (s *service) Logout(ctx context.Context, claims *UserTokenClaims) error {
	if claims.Sid == "" {
		return t7Error.InvalidToken.WithDetail("token has no session")
	}
	if err := s.cache.DeleteSession(ctx, claims.Sid); err != nil {
		return t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	return nil
}

func (s *service) endSession(ctx context.Context, sid string) {
	if err := s.cache.DeleteSession(ctx, sid); err != nil {
		s.log.WithContext(ctx).WithError(err).With("sid", sid).Error("fail to end session")
	}
}

func (s *service) tokens(sid, refreshSecret, userId string, role v1.Role, status v1.AccountStatus) (Tokens, error) {
	access, err := s.genAccessToken(sid, userId, role, status)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken:      access,
		AccessExpiresIn:  s.ttl.access,
		RefreshToken:     sid + "." + refreshSecret,
		RefreshExpiresIn: s.ttl.refresh,
	}, nil
}

// genAccessToken signs an access token. Role and status are informational only;
// the middleware always checks the current values.
func (s *service) genAccessToken(sid, userId string, role v1.Role, status v1.AccountStatus) (string, error) {
	now := time.Now()
	claims := UserTokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl.access)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
		Sid:    sid,
		UserId: userId,
		Role:   role.String(),
		Status: int(status),
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &claims).SignedString(s.jwtSecret)
	if err != nil {
		return "", t7Error.TokenSignFail.WithDetail(err.Error())
	}
	return signed, nil
}

// newRefreshSecret returns 256 random bits and their hash; only the hash is stored.
func newRefreshSecret() (secret, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", t7Error.TokenSignFail.WithDetail(err.Error())
	}
	secret = base64.RawURLEncoding.EncodeToString(b)
	return secret, hashSecret(secret), nil
}

func hashSecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}
