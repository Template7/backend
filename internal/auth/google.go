package auth

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	googleIssuer  = "https://accounts.google.com"
	googleJwksUrl = "https://www.googleapis.com/oauth2/v3/certs"

	// googleTokenUsedTtl: how long a used ID token is remembered, so it signs in
	// only once. Longer than the hour Google's ID tokens are valid.
	googleTokenUsedTtl = 2 * time.Hour
)

// GoogleIdentity is what a verified Google ID token says about its owner.
type GoogleIdentity struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	// HostedDomain is set for Google Workspace accounts only.
	HostedDomain string `json:"hd"`
}

// GoogleVerifier checks Google ID tokens.
type GoogleVerifier interface {
	// Verify checks the token's signature, issuer, audience and expiry.
	Verify(ctx context.Context, idToken string) (GoogleIdentity, error)
}

type googleVerifier struct {
	core *oidc.IDTokenVerifier
}

// NewGoogleVerifier verifies tokens issued to auth.google.clientId with Google's
// published keys, which are fetched on first use and when Google rotates them.
func NewGoogleVerifier(cfg *config.Config) GoogleVerifier {
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 10 * time.Second})
	return newGoogleVerifier(cfg.Auth.Google.ClientId, oidc.NewRemoteKeySet(ctx, googleJwksUrl))
}

func newGoogleVerifier(clientId string, keys oidc.KeySet) GoogleVerifier {
	return &googleVerifier{core: oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: clientId})}
}

func (v *googleVerifier) Verify(ctx context.Context, idToken string) (GoogleIdentity, error) {
	tk, err := v.core.Verify(ctx, idToken)
	if err != nil {
		return GoogleIdentity{}, err
	}
	var id GoogleIdentity
	if err := tk.Claims(&id); err != nil {
		return GoogleIdentity{}, err
	}
	return id, nil
}

// googleLogin is who may sign in as the admin with Google. Without a client id
// or any email, nobody can.
type googleLogin struct {
	clientId string
	emails   map[string]bool // lower case
	verifier GoogleVerifier
}

func newGoogleLogin(cfg *config.Config, verifier GoogleVerifier) googleLogin {
	g := googleLogin{
		clientId: strings.TrimSpace(cfg.Auth.Google.ClientId),
		emails:   map[string]bool{},
		verifier: verifier,
	}
	for _, e := range cfg.Auth.Google.AdminEmails {
		if e = normalizeEmail(e); e != "" {
			g.emails[e] = true
		}
	}
	return g
}

func (g googleLogin) enabled() bool { return g.clientId != "" && len(g.emails) > 0 }

// allows reports whether id is one of the admin's Google accounts. The email
// counts only where Google itself vouches for it (Gmail and Workspace): a Google
// account made with another provider's address keeps it after the address
// changed hands.
func (g googleLogin) allows(id GoogleIdentity) bool {
	email := normalizeEmail(id.Email)
	authoritative := strings.HasSuffix(email, "@gmail.com") || id.HostedDomain != ""
	return id.EmailVerified && authoritative && g.emails[email]
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (s *service) GoogleClientId() string {
	if !s.google.enabled() {
		return ""
	}
	return s.google.clientId
}

func (s *service) LoginAdminWithGoogle(ctx context.Context, idToken string) (Tokens, error) {
	if !s.google.enabled() {
		return Tokens{}, t7Error.GoogleSignInFail.WithDetail("not configured")
	}
	id, err := s.google.verifier.Verify(ctx, idToken)
	if err != nil {
		s.log.WithContext(ctx).WithError(err).Warn("google id token refused")
		return Tokens{}, t7Error.GoogleSignInFail
	}
	log := s.log.WithContext(ctx).With("email", id.Email).With("googleSub", id.Subject)
	if !s.google.allows(id) {
		log.Warn("google account is not an admin account")
		return Tokens{}, t7Error.GoogleAccountNotAllowed
	}

	// the token passed through the browser's URL: let it sign in only once. Only
	// the signed part counts, since a signature can be encoded in more than one way
	signed := idToken[:strings.LastIndexByte(idToken, '.')+1]
	n, err := s.cache.CountRequest(ctx, "googleIdToken:"+hashSecret(signed), googleTokenUsedTtl)
	if err != nil {
		return Tokens{}, t7Error.RedisOperationFail.WithDetail(err.Error())
	}
	if n > 1 {
		log.Warn("google id token replayed")
		return Tokens{}, t7Error.GoogleSignInFail
	}

	admin, err := s.db.GetUserWithRole(ctx, authV1.Role_admin.String())
	if db.IsNotFound(err) {
		return Tokens{}, t7Error.UserNotfound.WithDetail("no admin account, run create-admin")
	}
	if err != nil {
		return Tokens{}, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	if admin.Status == authV1.AccountStatus_blocked {
		return Tokens{}, t7Error.BlockedAccount
	}
	tokens, err := s.startSession(ctx, admin.Id, authV1.Role_admin, admin.Status)
	if err != nil {
		return Tokens{}, err
	}
	log.With("userId", admin.Id).Info("admin signed in with google")
	return tokens, nil
}
