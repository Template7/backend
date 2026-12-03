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
//     token (JWT with jti and sid, signed with the current key, kid in the header)
//     and a refresh token "<sid>.<secret>".
//   - Most routes only verify the access token: no Redis lookup. A logged-out
//     access token keeps working on them until it expires (10 minutes default).
//   - Sensitive routes also call CheckSession, so a logged-out session can't move
//     money, change the account or use admin routes.
//   - Refresh rotates: each refresh token works once and returns a new pair. The
//     successor secret is derived from the old one (HMAC), so a retry within
//     refreshGrace (lost response, two tabs refreshing at once) gets the same new
//     refresh token instead of looking like a replay. A replay after that ends the
//     session, since it means the token was copied.
//   - Refreshing extends the session (refreshTokenTtlHours), but never past
//     maxSessionDays after login: then the user has to log in again.
//   - Logout deletes the session; LogoutAll deletes all of a user's sessions.

// refreshGrace: how long after a rotation the previous refresh token may be
// presented again (and get the same successor).
const refreshGrace = 30 * time.Second

// Tokens is what login and refresh return.
type Tokens struct {
	AccessToken      string
	AccessExpiresIn  time.Duration
	RefreshToken     string
	RefreshExpiresIn time.Duration
}

// ParseToken verifies the access token's signature, issuer, audience and expiry.
// It does not look at the session; see CheckSession.
func (s *service) ParseToken(_ context.Context, token string) (*UserTokenClaims, error) {
	tk, err := jwt.ParseWithClaims(token, &UserTokenClaims{}, s.verificationKey,
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
	)
	if err != nil {
		return nil, t7Error.InvalidToken.WithDetail(err.Error())
	}

	claims, ok := tk.Claims.(*UserTokenClaims)
	if !ok {
		return nil, t7Error.TokenAssertionFail
	}
	return claims, nil
}

// verificationKey picks the secret named by the token's kid.
func (s *service) verificationKey(t *jwt.Token) (interface{}, error) {
	kid, _ := t.Header["kid"].(string)
	key, ok := s.keys.verify[kid]
	if !ok {
		return nil, errors.New("unknown signing key")
	}
	return key, nil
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
	secret, err := randomSecret()
	if err != nil {
		return Tokens{}, err
	}
	if err := s.cache.CreateSession(ctx, sid, userId, hashSecret(secret), s.ttl.session); err != nil {
		return Tokens{}, t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	return s.tokens(sid, secret, min(s.ttl.session.Idle, s.ttl.session.Max), userId, role, status)
}

// Refresh exchanges a refresh token for a new pair. Everything that can fail is
// checked before the token is rotated, so a failed refresh can be retried with
// the same token. The user must still exist and not be blocked; the new access
// token carries the current role.
func (s *service) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	sid, secret, ok := strings.Cut(refreshToken, ".")
	if !ok || sid == "" || secret == "" {
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("malformed")
	}

	userId, err := s.cache.GetSessionUser(ctx, sid)
	if errors.Is(err, cache.ErrSessionNotFound) {
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("no session")
	}
	if err != nil {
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

	oldHash := hashSecret(secret)
	newSecret := s.deriveRefreshSecret(sid, oldHash)
	res, ttl, err := s.cache.RotateSession(ctx, sid, userId, oldHash, hashSecret(newSecret), s.ttl.session, refreshGrace)
	switch {
	case errors.Is(err, cache.ErrRefreshReused):
		s.log.WithContext(ctx).With("sid", sid).With("userId", userId).Warn("refresh token replayed, session ended")
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("reused; session ended")
	case errors.Is(err, cache.ErrSessionNotFound):
		return Tokens{}, t7Error.InvalidRefreshToken.WithDetail("no session, or it reached its maximum age")
	case err != nil:
		return Tokens{}, t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	if res == cache.RetriedInGrace {
		s.log.WithContext(ctx).With("sid", sid).Info("refresh retried within grace period")
	}
	return s.tokens(sid, newSecret, ttl, userId, role, user.Status)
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

// LogoutAll ends every session of the user except keepSid (may be empty).
func (s *service) LogoutAll(ctx context.Context, userId string, keepSid string) (int, error) {
	n, err := s.cache.DeleteUserSessions(ctx, userId, keepSid)
	if err != nil {
		return n, t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	return n, nil
}

func (s *service) endSession(ctx context.Context, sid string) {
	if err := s.cache.DeleteSession(ctx, sid); err != nil {
		s.log.WithContext(ctx).WithError(err).With("sid", sid).Error("fail to end session")
	}
}

// tokens builds a token pair; refreshTtl is how long the session has left.
func (s *service) tokens(sid, refreshSecret string, refreshTtl time.Duration, userId string, role v1.Role, status v1.AccountStatus) (Tokens, error) {
	access, err := s.genAccessToken(sid, userId, role, status)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken:      access,
		AccessExpiresIn:  s.ttl.access,
		RefreshToken:     sid + "." + refreshSecret,
		RefreshExpiresIn: refreshTtl,
	}, nil
}

// genAccessToken signs an access token with the current key. Role and status are
// informational only; the middleware always checks the current values.
func (s *service) genAccessToken(sid, userId string, role v1.Role, status v1.AccountStatus) (string, error) {
	now := time.Now()
	claims := UserTokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Issuer:    tokenIssuer,
			Audience:  jwt.ClaimStrings{tokenAudience},
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl.access)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
		Sid:    sid,
		UserId: userId,
		Role:   role.String(),
		Status: int(status),
	}

	tk := jwt.NewWithClaims(jwt.SigningMethodHS256, &claims)
	tk.Header["kid"] = s.keys.currentKid
	signed, err := tk.SignedString(s.keys.current)
	if err != nil {
		return "", t7Error.TokenSignFail.WithDetail(err.Error())
	}
	return signed, nil
}

// deriveRefreshSecret is the successor of the refresh token whose hash is
// oldHash. Deterministic, so a retry gets the same successor; unguessable
// without the server key. Only hashes are stored.
func (s *service) deriveRefreshSecret(sid, oldHash string) string {
	return base64.RawURLEncoding.EncodeToString(hmacSha256(s.keys.refresh, []byte(sid+":"+oldHash)))
}

// randomSecret returns 256 random bits for a session's first refresh token.
func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", t7Error.TokenSignFail.WithDetail(err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}
