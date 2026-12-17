package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

const testClientId = "test-client.apps.googleusercontent.com"

var (
	googleKey, _ = rsa.GenerateKey(rand.Reader, 2048)
	// the real verifier, trusting googleKey instead of Google's published keys
	testGoogle = newGoogleVerifier(testClientId, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{googleKey.Public()}})
)

// idToken signs a Google ID token for owner@gmail.com with changes applied.
func idToken(t *testing.T, key *rsa.PrivateKey, changes jwt.MapClaims) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": googleIssuer, "aud": testClientId, "sub": "1", "jti": rand.Text(),
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		"email": "owner@gmail.com", "email_verified": true,
	}
	for k, v := range changes {
		claims[k] = v
	}
	s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const adminId = "0190a000-0000-7000-8000-00000000ad01"

// addAdmin creates the admin account, with a password that would be right.
func addAdmin(t *testing.T, s Auth, core *gorm.DB) {
	t.Helper()
	hash, err := HashPassword("admin-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Create(&models.User{Id: adminId, Username: "admin", Password: hash, Status: authV1.AccountStatus_activated}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.AddUserRole(ctx, adminId, authV1.Role_admin); err != nil {
		t.Fatal(err)
	}
}

func TestLogin_AdminPasswordIsRefused(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	addAdmin(t, s, core)
	_, err := s.Login(ctx, "admin", "admin-password", "10.0.0.1")
	wantCode(t, err, t7Error.SignInFail)
	// nor does being blocked show that the password was right
	core.Model(&models.User{}).Where("id = ?", adminId).Update("status", authV1.AccountStatus_blocked)
	_, err = s.Login(ctx, "admin", "admin-password", "10.0.0.1")
	wantCode(t, err, t7Error.SignInFail)
}

func TestLoginAdminWithGoogle(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	addAdmin(t, s, core)

	for name, c := range map[string]jwt.MapClaims{
		"gmail":              nil,
		"upper case":         {"email": "OWNER@gmail.com"},
		"google workspace":   {"email": "boss@example.com", "hd": "example.com"},
		"issuer, short form": {"iss": "accounts.google.com"},
	} {
		t.Run(name, func(t *testing.T) {
			tk, err := s.LoginAdminWithGoogle(ctx, idToken(t, googleKey, c))
			if err != nil {
				t.Fatal(err)
			}
			claims, err := s.ParseToken(ctx, tk.AccessToken)
			if err != nil || claims.UserId != adminId || claims.Role != authV1.Role_admin.String() {
				t.Fatalf("claims = %+v, %v", claims, err)
			}
			if _, err := s.Refresh(ctx, tk.RefreshToken); err != nil {
				t.Fatalf("refresh: %v", err)
			}
		})
	}
}

func TestLoginAdminWithGoogle_Refuses(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	addAdmin(t, s, core)
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{
		"iss": googleIssuer, "aud": testClientId, "exp": time.Now().Add(time.Hour).Unix(),
		"email": "owner@gmail.com", "email_verified": true,
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)

	for name, c := range map[string]struct {
		token string
		want  *t7Error.Error
	}{
		"another gmail":        {idToken(t, googleKey, jwt.MapClaims{"email": "stranger@gmail.com"}), t7Error.GoogleAccountNotAllowed},
		"unverified email":     {idToken(t, googleKey, jwt.MapClaims{"email_verified": false}), t7Error.GoogleAccountNotAllowed},
		"not a google mailbox": {idToken(t, googleKey, jwt.MapClaims{"email": "boss@example.com"}), t7Error.GoogleAccountNotAllowed},
		"no email":             {idToken(t, googleKey, jwt.MapClaims{"email": ""}), t7Error.GoogleAccountNotAllowed},
		"another app's token":  {idToken(t, googleKey, jwt.MapClaims{"aud": "other-client"}), t7Error.GoogleSignInFail},
		"another issuer":       {idToken(t, googleKey, jwt.MapClaims{"iss": "https://evil.example"}), t7Error.GoogleSignInFail},
		"expired":              {idToken(t, googleKey, jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}), t7Error.GoogleSignInFail},
		"signed by someone":    {idToken(t, otherKey, nil), t7Error.GoogleSignInFail},
		"unsigned":             {unsigned, t7Error.GoogleSignInFail},
		"not a token":          {"garbage", t7Error.GoogleSignInFail},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.LoginAdminWithGoogle(ctx, c.token)
			wantCode(t, err, c.want)
		})
	}
}

func TestLoginAdminWithGoogle_TokenWorksOnce(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	addAdmin(t, s, core)
	tk := idToken(t, googleKey, nil)
	if _, err := s.LoginAdminWithGoogle(ctx, tk); err != nil {
		t.Fatal(err)
	}
	_, err := s.LoginAdminWithGoogle(ctx, tk)
	wantCode(t, err, t7Error.GoogleSignInFail)

	// the same signature, with its unused trailing base64 bits changed
	const abc = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for i := range abc {
		if abc[i] == tk[len(tk)-1] {
			_, err = s.LoginAdminWithGoogle(ctx, tk[:len(tk)-1]+string(abc[i^1]))
			wantCode(t, err, t7Error.GoogleSignInFail)
		}
	}
}

func TestLoginAdminWithGoogle_NoAdminOrBlocked(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	_, err := s.LoginAdminWithGoogle(ctx, idToken(t, googleKey, nil))
	wantCode(t, err, t7Error.UserNotfound)

	addAdmin(t, s, core)
	core.Model(&models.User{}).Where("id = ?", adminId).Update("status", authV1.AccountStatus_blocked)
	_, err = s.LoginAdminWithGoogle(ctx, idToken(t, googleKey, nil))
	wantCode(t, err, t7Error.BlockedAccount)
}

type unusedVerifier struct{}

func (unusedVerifier) Verify(context.Context, string) (GoogleIdentity, error) {
	return GoogleIdentity{}, errors.New("must not be asked")
}

func TestGoogleLogin_OffUnlessFullyConfigured(t *testing.T) {
	for name, set := range map[string]func(*config.Config){
		"no client id": func(c *config.Config) { c.Auth.Google.AdminEmails = []string{"owner@gmail.com"} },
		"no emails":    func(c *config.Config) { c.Auth.Google.ClientId = testClientId },
		"blank emails": func(c *config.Config) {
			c.Auth.Google.ClientId = testClientId
			c.Auth.Google.AdminEmails = []string{" "}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{}
			set(cfg)
			s := &service{google: newGoogleLogin(cfg, unusedVerifier{})}
			if id := s.GoogleClientId(); id != "" {
				t.Fatalf("client id = %q", id)
			}
			_, err := s.LoginAdminWithGoogle(ctx, "x")
			wantCode(t, err, t7Error.GoogleSignInFail)
		})
	}
}
