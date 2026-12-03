package user

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache/cachetest"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
	"gorm.io/gorm"
)

var ctx = context.Background()

// fakeRoles keeps roles in memory and, like the casbin adapter, in the
// casbin_rule table (the admin checks read it); failAdd makes AddUserRole fail.
type fakeRoles struct {
	auth.Auth
	core    *gorm.DB
	mu      sync.Mutex
	roles   map[string]authV1.Role
	failAdd bool
}

func (f *fakeRoles) AddUserRole(_ context.Context, userId string, role authV1.Role) error {
	if f.failAdd {
		return errors.New("casbin down")
	}
	f.set(userId, role)
	return nil
}

func (f *fakeRoles) DeleteUserRoles(_ context.Context, userId string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.roles, userId)
	return f.core.Exec(`DELETE FROM casbin_rule WHERE ptype = 'g' AND v0 = ?`, userId).Error
}

func (f *fakeRoles) SetUserRole(_ context.Context, userId string, role authV1.Role) error {
	f.set(userId, role)
	return nil
}

// set replaces userId's role.
func (f *fakeRoles) set(userId string, role authV1.Role) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roles[userId] = role
	f.core.Exec(`DELETE FROM casbin_rule WHERE ptype = 'g' AND v0 = ?`, userId)
	f.core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, ?)`, userId, role.String())
}

func (f *fakeRoles) role(userId string) (authV1.Role, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.roles[userId]
	return r, ok
}

func (f *fakeRoles) LogoutAll(_ context.Context, _ string, _ string) (int, error) {
	return 0, nil
}

func (f *fakeRoles) GetUserRole(_ context.Context, userId string) (authV1.Role, error) {
	r, ok := f.role(userId)
	if !ok {
		return 0, t7Error.UserHasNoRole
	}
	return r, nil
}

type fixture struct {
	svc   Service
	core  *gorm.DB
	roles *fakeRoles
	cache *cachetest.Memory
}

func setup(t *testing.T) fixture {
	t.Helper()
	client, core := dbtest.New(t)
	f := fixture{core: core, roles: &fakeRoles{core: core, roles: map[string]authV1.Role{}}, cache: cachetest.New()}
	f.svc = New(f.roles, client, f.cache, logger.New("error", "console", "test"))
	return f
}

// operator is the admin making admin changes in tests
const operator = "0190a000-0000-7000-8000-0000000ad818"

func newUserReq(name string) *userV1.CreateUserRequest {
	return &userV1.CreateUserRequest{Username: name, Password: "pass-" + name, Role: authV1.Role_user, Nickname: name}
}

func wantCode(t *testing.T, err error, want *t7Error.Error) {
	t.Helper()
	got, ok := t7Error.ToT7Error(err)
	if !ok || got.Code != want.Code {
		t.Fatalf("want %s, got %v", want.Message, err)
	}
}

func TestCreateUser_CreatesUserWalletRoleAndCode(t *testing.T) {
	f := setup(t)

	userId, code, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil || userId == "" || code == "" {
		t.Fatalf("create: id=%q code=%q err=%v", userId, code, err)
	}
	if status, _ := f.svc.GetStatus(ctx, userId); status != authV1.AccountStatus_initialized {
		t.Fatalf("status = %v, want initialized", status)
	}
	if n := dbtest.Count(t, f.core, &models.Wallet{}); n != 1 {
		t.Fatalf("wallets = %d, want 1", n)
	}
	if n := dbtest.Count(t, f.core, &models.Balance{}); n != int64(len(defaultCurrencies)) {
		t.Fatalf("balances = %d", n)
	}
	if r, _ := f.roles.role(userId); r != authV1.Role_user {
		t.Fatal("role not assigned")
	}
}

func TestCreateUser_DuplicateUsername(t *testing.T) {
	f := setup(t)
	if _, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice")); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	wantCode(t, err, t7Error.UserAlreadyExist)
	if n := dbtest.Count(t, f.core, &models.Wallet{}); n != 1 {
		t.Fatalf("wallets = %d, want 1 (no partial second user)", n)
	}
}

func TestCreateUser_RoleFailureRollsBackUser(t *testing.T) {
	f := setup(t)
	f.roles.failAdd = true

	if _, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice")); err == nil {
		t.Fatal("want error")
	}
	if n := dbtest.Count(t, f.core, &models.User{}); n != 0 {
		t.Fatalf("users = %d, want 0", n)
	}
	if n := dbtest.Count(t, f.core, &models.Wallet{}); n != 0 {
		t.Fatalf("wallets = %d, want 0", n)
	}
}

func TestActivateUser_CodeIsOneTime(t *testing.T) {
	f := setup(t)
	userId, code, _ := f.svc.CreateUser(ctx, operator, newUserReq("alice"))

	wantCode(t, f.svc.ActivateUser(ctx, operator, userId, "wrong"), t7Error.IncorrectVerifyCode)
	wantCode(t, f.svc.ActivateUser(ctx, operator, userId, ""), t7Error.IncorrectVerifyCode)

	if err := f.svc.ActivateUser(ctx, operator, userId, code); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.svc.GetStatus(ctx, userId); status != authV1.AccountStatus_activated {
		t.Fatalf("status = %v", status)
	}
	if f.cache.Has(userId) {
		t.Fatal("code must be deleted after use")
	}
	wantCode(t, f.svc.ActivateUser(ctx, operator, userId, code), t7Error.IncorrectVerifyCode)
}

func TestDeleteUser(t *testing.T) {
	f := setup(t)
	userId, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("alice"))

	if err := f.svc.DeleteUser(ctx, operator, userId); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.roles.role(userId); ok {
		t.Fatal("role must be removed")
	}
	if f.cache.Has(userId) {
		t.Fatal("activation code must be removed")
	}
	_, err := f.svc.GetStatus(ctx, userId)
	wantCode(t, err, t7Error.UserNotfound)
	wantCode(t, f.svc.DeleteUser(ctx, operator, userId), t7Error.UserNotfound)
}

func TestGetInfoAndUpdate(t *testing.T) {
	f := setup(t)
	userId, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("alice"))

	if err := f.svc.UpdateInfo(ctx, userId, models.UserInfo{Nickname: "Ali"}); err != nil {
		t.Fatal(err)
	}
	info, err := f.svc.GetInfo(ctx, userId)
	if err != nil || info.Nickname != "Ali" || info.Role != authV1.Role_user {
		t.Fatalf("info = %+v, %v", info, err)
	}
	wantCode(t, f.svc.UpdateInfo(ctx, "0190a000-0000-7000-8000-000000000000", models.UserInfo{Nickname: "x"}), t7Error.UserNotfound)
}

func TestCreateUser_PasswordOverBcryptLimitIsBadRequest(t *testing.T) {
	f := setup(t)
	req := newUserReq("alice")
	req.Password = strings.Repeat("x", auth.MaxPasswordBytes+1)
	_, _, err := f.svc.CreateUser(ctx, operator, req)
	wantCode(t, err, t7Error.InvalidBody)
}

func TestCreateUser_CacheDownStillCreatesThenReissue(t *testing.T) {
	f := setup(t)
	f.cache.Down = true
	userId, code, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil || userId == "" || code != "" {
		t.Fatalf("create: id=%q code=%q err=%v; want an id, no code, no error", userId, code, err)
	}

	f.cache.Down = false
	code, err = f.svc.ReissueActivationCode(ctx, operator, userId)
	if err != nil || code == "" {
		t.Fatalf("reissue: %q, %v", code, err)
	}
	if err := f.svc.ActivateUser(ctx, operator, userId, code); err != nil {
		t.Fatal(err)
	}
	// activated accounts get no new code
	_, err = f.svc.ReissueActivationCode(ctx, operator, userId)
	wantCode(t, err, t7Error.InvalidBody)
}

func TestReissueActivationCode_ReplacesOldCode(t *testing.T) {
	f := setup(t)
	userId, oldCode, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil {
		t.Fatal(err)
	}
	newCode, err := f.svc.ReissueActivationCode(ctx, operator, userId)
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.ActivateUser(ctx, operator, userId, oldCode), t7Error.IncorrectVerifyCode)
	if err := f.svc.ActivateUser(ctx, operator, userId, newCode); err != nil {
		t.Fatal(err)
	}
}

func TestGetStatus_CachedAndClearedOnChange(t *testing.T) {
	f := setup(t)
	userId, code, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := f.svc.GetStatus(ctx, userId); st != authV1.AccountStatus_initialized {
		t.Fatalf("status = %v", st)
	}

	// a change made outside the service is served from cache...
	f.core.Model(&models.User{}).Where("id = ?", userId).Update("status", authV1.AccountStatus_blocked)
	if st, _ := f.svc.GetStatus(ctx, userId); st != authV1.AccountStatus_initialized {
		t.Fatalf("want cached status, got %v", st)
	}
	f.core.Model(&models.User{}).Where("id = ?", userId).Update("status", authV1.AccountStatus_initialized)

	// ...while a change made by the service is visible at once
	if err := f.svc.ActivateUser(ctx, operator, userId, code); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.svc.GetStatus(ctx, userId); st != authV1.AccountStatus_activated {
		t.Fatalf("status after activation = %v", st)
	}
	if err := f.svc.DeleteUser(ctx, operator, userId); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.GetStatus(ctx, userId)
	wantCode(t, err, t7Error.UserNotfound)
}

func TestGetStatus_CacheDownReadsDb(t *testing.T) {
	f := setup(t)
	userId, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil {
		t.Fatal(err)
	}
	f.cache.Down = true
	if st, err := f.svc.GetStatus(ctx, userId); err != nil || st != authV1.AccountStatus_initialized {
		t.Fatalf("status = %v, %v", st, err)
	}
}

func TestDeleteUser_RefusedWhileWalletHoldsMoney(t *testing.T) {
	f := setup(t)
	userId, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	f.core.Exec(`UPDATE balance SET amount = 1 WHERE currency = 'usd'`)

	wantCode(t, f.svc.DeleteUser(ctx, operator, userId), t7Error.WalletNotEmpty)
	if _, err := f.svc.GetStatus(ctx, userId); err != nil {
		t.Fatalf("user must still exist: %v", err)
	}
}

func TestMalformedIdsAreNotFound(t *testing.T) {
	f := setup(t)
	wantCode(t, f.svc.DeleteUser(ctx, operator, "nope"), t7Error.UserNotfound)
	wantCode(t, f.svc.ActivateUser(ctx, operator, "nope", "code"), t7Error.UserNotfound)
	wantCode(t, f.svc.SetStatus(ctx, operator, "nope", authV1.AccountStatus_blocked), t7Error.UserNotfound)
	wantCode(t, f.svc.SetRole(ctx, operator, "nope", authV1.Role_user), t7Error.UserNotfound)
	_, err := f.svc.GetInfo(ctx, "nope")
	wantCode(t, err, t7Error.UserNotfound)
	_, _, err = f.svc.ListUsers(ctx, "nope", 10)
	wantCode(t, err, t7Error.InvalidBody)
}

func TestAdminCantChangeOwnAccount(t *testing.T) {
	f := setup(t)
	me, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("me"))
	f.roles.set(me, authV1.Role_admin)

	wantCode(t, f.svc.SetStatus(ctx, me, me, authV1.AccountStatus_blocked), t7Error.CannotChangeOwnAccount)
	wantCode(t, f.svc.SetRole(ctx, me, me, authV1.Role_user), t7Error.CannotChangeOwnAccount)
	wantCode(t, f.svc.DeleteUser(ctx, me, me), t7Error.CannotChangeOwnAccount)
}

func TestLastActiveAdminIsKept(t *testing.T) {
	f := setup(t)
	a, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("a"))
	b, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("b"))
	f.roles.set(a, authV1.Role_admin)
	f.roles.set(b, authV1.Role_admin)

	// two admins: one may demote the other...
	if err := f.svc.SetRole(ctx, a, b, authV1.Role_user); err != nil {
		t.Fatal(err)
	}
	// ...but now a is the last one (the operator here stands for a script or
	// a user being re-promoted later)
	wantCode(t, f.svc.SetRole(ctx, operator, a, authV1.Role_user), t7Error.LastAdmin)
	wantCode(t, f.svc.SetStatus(ctx, operator, a, authV1.AccountStatus_blocked), t7Error.LastAdmin)
	wantCode(t, f.svc.DeleteUser(ctx, operator, a), t7Error.LastAdmin)
	// changes that keep a admin are fine
	if err := f.svc.SetStatus(ctx, operator, a, authV1.AccountStatus_activated); err != nil {
		t.Fatal(err)
	}

	// a blocked admin doesn't count as another admin
	f.roles.set(b, authV1.Role_admin)
	if err := f.svc.SetStatus(ctx, a, b, authV1.AccountStatus_blocked); err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.svc.SetRole(ctx, operator, a, authV1.Role_user), t7Error.LastAdmin)
}

func TestAdminsRemovingEachOtherAtOnce_OneIsKept(t *testing.T) {
	for i := 0; i < 5; i++ {
		f := setup(t)
		a, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("a"))
		b, _, _ := f.svc.CreateUser(ctx, operator, newUserReq("b"))
		f.roles.set(a, authV1.Role_admin)
		f.roles.set(b, authV1.Role_admin)

		errs := make(chan error, 2)
		go func() { errs <- f.svc.SetRole(ctx, a, b, authV1.Role_user) }()
		go func() { errs <- f.svc.SetStatus(ctx, b, a, authV1.AccountStatus_blocked) }()
		e1, e2 := <-errs, <-errs
		if (e1 == nil) == (e2 == nil) {
			t.Fatalf("want exactly one change to pass, got %v and %v", e1, e2)
		}
		if e1 != nil {
			wantCode(t, e1, t7Error.LastAdmin)
		} else {
			wantCode(t, e2, t7Error.LastAdmin)
		}
	}
}

type auditRow struct {
	ActorId, Action, TargetId string
	Detail                    string
}

func auditLog(t *testing.T, core *gorm.DB) []auditRow {
	t.Helper()
	var rows []auditRow
	if err := core.Raw(`SELECT actor_id, action, target_id, detail::text AS detail FROM audit_log ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestAdminActionsAreAudited(t *testing.T) {
	f := setup(t)
	other, _ := dbtest.SeedUser(t, f.core, "other-admin", 0) // so alice isn't the last admin
	f.roles.set(other, authV1.Role_admin)
	userId, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice"))
	if err != nil {
		t.Fatal(err)
	}
	code, err := f.svc.ReissueActivationCode(ctx, operator, userId)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ActivateUser(ctx, operator, userId, code); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetRole(ctx, operator, userId, authV1.Role_admin); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetStatus(ctx, operator, userId, authV1.AccountStatus_blocked); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteUser(ctx, operator, userId); err != nil {
		t.Fatal(err)
	}
	// refused changes leave no entry
	wantCode(t, f.svc.SetStatus(ctx, userId, userId, authV1.AccountStatus_blocked), t7Error.CannotChangeOwnAccount)
	wantCode(t, f.svc.ActivateUser(ctx, operator, userId, "wrong"), t7Error.IncorrectVerifyCode)

	want := []auditRow{
		{operator, "user.create", userId, `{"role": "user", "username": "alice"}`},
		{operator, "user.activationCode", userId, `{}`},
		{operator, "user.activate", userId, `{}`},
		{operator, "user.role", userId, `{"role": "admin"}`},
		{operator, "user.status", userId, `{"status": "blocked"}`},
		{operator, "user.delete", userId, `{"username": "alice"}`},
	}
	got := auditLog(t, f.core)
	if len(got) != len(want) {
		t.Fatalf("audit log = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if strings.Contains(got[0].Detail, "pass") || strings.Contains(got[1].Detail, code) {
		t.Fatal("secrets must not be audited")
	}
}

func TestCreateUser_RoleFailureLeavesNoAudit(t *testing.T) {
	f := setup(t)
	f.roles.failAdd = true
	if _, _, err := f.svc.CreateUser(ctx, operator, newUserReq("alice")); err == nil {
		t.Fatal("want error")
	}
	if rows := auditLog(t, f.core); len(rows) != 0 {
		t.Fatalf("audit log = %+v, want empty", rows)
	}
}
