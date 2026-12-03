package t7Error

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestError_Error(t *testing.T) {
	if got, want := InvalidBody.Error(), "error code: 1025, message: invalid body"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	// the detail must reach the logs, which use Error()
	if got, want := DbOperationFail.WithDetail("deadlock").Error(), "error code: 1027, message: db operation fail, detail: deadlock"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestError_GetStatus(t *testing.T) {
	if got := (Error{}).GetStatus(); got != http.StatusInternalServerError {
		t.Errorf("unset status = %d, want 500", got)
	}
	if got := InvalidBody.GetStatus(); got != http.StatusBadRequest {
		t.Errorf("InvalidBody status = %d, want 400", got)
	}
}

func TestError_WithDetailCopies(t *testing.T) {
	withDetail := InvalidBody.WithDetail("detail")
	if withDetail.Code != InvalidBody.Code || withDetail.Message != InvalidBody.Message || withDetail.GetStatus() != InvalidBody.GetStatus() {
		t.Errorf("WithDetail changed code, message or status: %+v", withDetail)
	}
	if InvalidBody.Detail != "" {
		t.Errorf("WithDetail modified the shared error: %q", InvalidBody.Detail)
	}
}

func TestToT7Error(t *testing.T) {
	wrapped := fmt.Errorf("wrap: %w", WalletNotFound.WithDetail("x"))
	got, ok := ToT7Error(wrapped)
	if !ok || got.Code != WalletNotFound.Code {
		t.Fatalf("ToT7Error(wrapped) = %v, %v", got, ok)
	}
	if _, ok := ToT7Error(errors.New("plain")); ok {
		t.Fatal("plain error must not convert")
	}
}

// codes are public API; pin a few so a reordered const block fails the build
func TestCodesAreStable(t *testing.T) {
	cases := map[*Error]Code{
		InvalidBody:              1025,
		DbOperationFail:          1027,
		UserNotfound:             1032,
		SignInFail:               1034,
		InvalidToken:             1040,
		WalletNotFound:           1042,
		Unknown:                  1046,
		InsufficientBalance:      1047,
		TooManyAttempts:          1050,
		InvalidRefreshToken:      1054,
		SessionEnded:             1055,
		WrongPassword:            1056,
		TooManyRequests:          1057,
		PayloadTooLarge:          1058,
		RouteNotFound:            1059,
		WalletNotEmpty:           1060,
		CannotChangeOwnAccount:   1061,
		BalanceLimitExceeded:     1063,
		ReceiverNotActive:        1064,
		TooManyPendingDeposits:   1065,
		DepositRequestNotFound:   1066,
		DepositRequestNotPending: 1067,
	}
	for e, want := range cases {
		if e.Code != want {
			t.Errorf("%s: code %d, want %d", e.Message, e.Code, want)
		}
	}
}
