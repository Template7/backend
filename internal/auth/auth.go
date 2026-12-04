package auth

import (
	"context"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

// Login checks the credentials, starts a session and returns its tokens.
//
// Attempts are counted per username and per client IP. Each attempt is reserved
// (counted) atomically before the password is checked, so parallel guesses can't
// all slip in under the limit; the reservation is kept only if the password was
// wrong. Once a count passes its limit, logins are refused with TooManyAttempts
// until the window ends, even with the right password. A successful login clears
// the username's count. A blocked account is refused with BlockedAccount once
// its password checks out (not counted as a failure). If the cache is unavailable, logins are not limited
// (fail open).
func (s *service) Login(ctx context.Context, username string, password string, clientIp string) (Tokens, error) {
	keys := s.failureKeys(username, clientIp)
	reserved, limited := s.reserveAttempt(ctx, keys)
	if limited {
		s.release(ctx, reserved)
		return Tokens{}, t7Error.TooManyAttempts
	}

	tokens, err := s.checkCredentials(ctx, username, password)
	if err != nil {
		if t7Err, ok := t7Error.ToT7Error(err); ok && t7Err.Code == t7Error.SignInFail.Code {
			return Tokens{}, err // keep the reservation: it is the failure count
		}
		s.release(ctx, reserved) // a server error is not the caller's failed attempt
		return Tokens{}, err
	}

	if keys.user != "" {
		if err := s.cache.ResetLoginFailures(ctx, keys.user); err != nil {
			s.log.WithContext(ctx).WithError(err).Warn("fail to reset login failures")
		}
	}
	if keys.ip != "" {
		s.release(ctx, []string{keys.ip})
	}
	return tokens, nil
}

func (s *service) checkCredentials(ctx context.Context, username string, password string) (Tokens, error) {
	user, err := s.db.GetUser(ctx, username)
	if db.IsNotFound(err) {
		// same answer and similar timing as a wrong password, so usernames can't be probed
		checkPasswordHash(password, dummyPasswordHash)
		return Tokens{}, t7Error.SignInFail
	}
	if err != nil {
		return Tokens{}, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	if !checkPasswordHash(password, user.Password) {
		return Tokens{}, t7Error.SignInFail
	}
	// only after the password, so the status can't be probed without it
	if user.Status == authV1.AccountStatus_blocked {
		return Tokens{}, t7Error.BlockedAccount
	}

	role, err := s.GetUserRole(ctx, user.Id)
	if err != nil {
		return Tokens{}, err
	}
	return s.startSession(ctx, user.Id, role, user.Status)
}

type failureKeys struct {
	user string
	ip   string // empty when the client IP is unknown
}

func (s *service) failureKeys(username string, clientIp string) failureKeys {
	k := failureKeys{user: "user:" + username}
	if clientIp != "" {
		k.ip = "ip:" + clientIp
	}
	return k
}

// reserveAttempt counts one attempt on each key and reports whether any count
// is now over its limit. It returns the keys it counted.
func (s *service) reserveAttempt(ctx context.Context, keys failureKeys) (reserved []string, limited bool) {
	for _, k := range []struct {
		key   string
		limit int64
	}{{keys.user, s.limits.perUser}, {keys.ip, s.limits.perIp}} {
		if k.key == "" {
			continue
		}
		n, err := s.cache.IncrLoginFailures(ctx, k.key, s.limits.window)
		if err != nil {
			s.log.WithContext(ctx).WithError(err).Error("fail to count login attempt, not limiting")
			continue
		}
		reserved = append(reserved, k.key)
		if n > k.limit {
			limited = true
		}
	}
	return reserved, limited
}

// release takes back the attempts counted on keys.
func (s *service) release(ctx context.Context, keys []string) {
	for _, key := range keys {
		if err := s.cache.DecrLoginFailures(ctx, key); err != nil {
			s.log.WithContext(ctx).WithError(err).Warn("fail to release login attempt")
		}
	}
}

func (s *service) CheckPermission(ctx context.Context, sub, obj, act string) bool {
	ok, err := s.core.Enforce(sub, obj, act)
	if err != nil {
		s.log.WithContext(ctx).WithError(err).With("sub", sub).With("obj", obj).With("act", act).Error("fail to check permission")
		return false
	}
	return ok
}
