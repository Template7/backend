package auth

import (
	"context"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

// Login checks the credentials, starts a session and returns its tokens.
//
// Failed attempts are counted three ways within the window:
//   - per username and client IP (perUser): one place guessing one password;
//   - per client IP (perIp): one place spraying many usernames;
//   - per username from any IP (perAccount): guessing spread over many IPs. This
//     one is not enforced on an IP the account logged in from recently, so
//     nobody can lock an account (the admin's above all) out of the networks it
//     already uses by failing logins for it from elsewhere.
//
// Each attempt is reserved (counted) atomically before the password is checked,
// so parallel guesses can't all slip in under a limit; the reservation is kept
// only if the password was wrong. Once a count passes its limit, logins are
// refused with TooManyAttempts until the window ends, even with the right
// password. A successful login clears its username and IP count and remembers
// the IP. A blocked account is refused with BlockedAccount once its password
// checks out (not counted as a failure). If the cache is unavailable, logins
// are not limited (fail open).
//
// The admin has no password login (see LoginAdminWithGoogle): it is refused like
// a wrong password, even with the right one.
func (s *service) Login(ctx context.Context, username string, password string, clientIp string) (Tokens, error) {
	keys := s.failureKeys(ctx, username, clientIp)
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

	if keys.userIp != "" {
		if err := s.cache.ResetLoginFailures(ctx, keys.userIp); err != nil {
			s.log.WithContext(ctx).WithError(err).Warn("fail to reset login failures")
		}
		if err := s.cache.RememberLoginIp(ctx, keys.userIp, knownIpTtl); err != nil {
			s.log.WithContext(ctx).WithError(err).Warn("fail to remember login ip")
		}
	}
	s.release(ctx, []string{keys.ip, keys.account})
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

	// everything below only after the password, so nothing can be probed without it
	role, err := s.GetUserRole(ctx, user.Id)
	if err != nil {
		return Tokens{}, err
	}
	if role == authV1.Role_admin {
		return Tokens{}, t7Error.SignInFail
	}
	if user.Status == authV1.AccountStatus_blocked {
		return Tokens{}, t7Error.BlockedAccount
	}
	return s.startSession(ctx, user.Id, role, user.Status)
}

type failureKeys struct {
	userIp  string // username and IP; empty when the client IP is unknown
	ip      string // empty when the client IP is unknown
	account string // empty when the account's limit doesn't apply (a known IP)
}

func (s *service) failureKeys(ctx context.Context, username string, clientIp string) failureKeys {
	k := failureKeys{account: "user:" + username}
	if clientIp == "" {
		return k
	}
	k.userIp = "user:" + username + "@" + clientIp
	k.ip = "ip:" + clientIp
	known, err := s.cache.IsKnownLoginIp(ctx, k.userIp)
	if err != nil {
		s.log.WithContext(ctx).WithError(err).Warn("fail to check login ip, treating it as new")
	}
	if known {
		k.account = ""
	}
	return k
}

// reserveAttempt counts one attempt on each key and reports whether any count
// is now over its limit. It returns the keys it counted.
func (s *service) reserveAttempt(ctx context.Context, keys failureKeys) (reserved []string, limited bool) {
	for _, k := range []struct {
		key   string
		limit int64
	}{{keys.userIp, s.limits.perUser}, {keys.ip, s.limits.perIp}, {keys.account, s.limits.perAccount}} {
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
		if key == "" {
			continue
		}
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
