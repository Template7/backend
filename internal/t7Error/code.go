package t7Error

import "net/http"

// Codes are part of the public API: never reorder or delete a line, replace a
// retired code with _ so the ones after it keep their values, and add new codes
// at the end.
const (
	_                   Code = iota + 1024 // retired: UnAuthorized
	codeInvalidBody                        // 1025
	_                                      // retired: DbConnectionFail
	codeDbOperationFail                    // 1027
	_                                      // retired: InvalidDocumentId
	_                                      // retired: HttpOperationFail
	_                                      // retired: HttpUnexpectedResponseCode
	codeHashFail                           // 1031
	codeUserNotfound
	codeUserAlreadyExist
	codeSignInFail
	_ // retired: VerifyCodeExpired
	codeIncorrectVerifyCode
	codeRedisOperationFail
	codeTokenSignFail
	codeTokenAssertionFail
	codeInvalidToken
	_ // retired: DecodeFail
	codeWalletNotFound
	_ // retired: PasswordIncorrect
	codeUserHasNoRole
	codeBlockedAccount
	codeUnknown
	codeInsufficientBalance
	codeForbidden
	codeAccountNotActivated
	codeTooManyAttempts
	codeReceiverWalletNotFound
	codeIdempotencyKeyReused
	codeNotReady
	codeInvalidRefreshToken
	codeSessionEnded
	codeWrongPassword
	codeTooManyRequests
	codePayloadTooLarge
	codeRouteNotFound
	codeWalletNotEmpty
	codeCannotChangeOwnAccount
	_ // retired: LastAdmin
	codeBalanceLimitExceeded
	codeReceiverNotActive
	codeTooManyPendingRequests
	codeRequestNotFound
	codeRequestNotPending
	codeGoogleSignInFail
	codeGoogleAccountNotAllowed
)

var (
	Unknown = &Error{
		Code:    codeUnknown,
		Message: "unknown",
		status:  http.StatusInternalServerError,
	}

	BlockedAccount = &Error{
		Code:    codeBlockedAccount,
		Message: "blocked account",
		status:  http.StatusForbidden,
	}

	UserHasNoRole = &Error{
		Code:    codeUserHasNoRole,
		Message: "user has no role",
		status:  http.StatusForbidden,
	}

	InvalidBody = &Error{
		Code:    codeInvalidBody,
		Message: "invalid body",
		status:  http.StatusBadRequest,
	}

	DbOperationFail = &Error{
		Code:    codeDbOperationFail,
		Message: "db operation fail",
		status:  http.StatusInternalServerError,
	}

	HashFail = &Error{
		Code:    codeHashFail,
		Message: "Hash fail",
		status:  http.StatusInternalServerError,
	}

	UserNotfound = &Error{
		Code:    codeUserNotfound,
		Message: "user not found",
		status:  http.StatusNotFound,
	}
	UserAlreadyExist = &Error{
		Code:    codeUserAlreadyExist,
		Message: "user already exist",
		status:  http.StatusConflict,
	}
	SignInFail = &Error{
		Code:    codeSignInFail,
		Message: "Invalid user name or password",
		status:  http.StatusUnauthorized,
	}

	IncorrectVerifyCode = &Error{
		Code:    codeIncorrectVerifyCode,
		Message: "incorrect verify code",
		status:  http.StatusBadRequest,
	}

	RedisOperationFail = &Error{
		Code:    codeRedisOperationFail,
		Message: "redis operation fail",
		status:  http.StatusInternalServerError,
	}

	TokenSignFail = &Error{
		Code:    codeTokenSignFail,
		Message: "token sign fail",
		status:  http.StatusInternalServerError,
	}
	TokenAssertionFail = &Error{
		Code:    codeTokenAssertionFail,
		Message: "token assertion fail",
		status:  http.StatusUnauthorized,
	}
	InvalidToken = &Error{
		Code:    codeInvalidToken,
		Message: "invalid token",
		status:  http.StatusUnauthorized,
	}

	WalletNotFound = &Error{
		Code:    codeWalletNotFound,
		Message: "wallet not found",
		status:  http.StatusNotFound,
	}
	ReceiverWalletNotFound = &Error{
		Code:    codeReceiverWalletNotFound,
		Message: "receiver wallet not found",
		status:  http.StatusNotFound,
	}

	InsufficientBalance = &Error{
		Code:    codeInsufficientBalance,
		Message: "insufficient balance",
		status:  http.StatusBadRequest,
	}

	IdempotencyKeyReused = &Error{
		Code:    codeIdempotencyKeyReused,
		Message: "idempotency key was already used for a different request",
		status:  http.StatusUnprocessableEntity,
	}

	Forbidden = &Error{
		Code:    codeForbidden,
		Message: "permission denied",
		status:  http.StatusForbidden,
	}

	AccountNotActivated = &Error{
		Code:    codeAccountNotActivated,
		Message: "account not activated",
		status:  http.StatusForbidden,
	}

	TooManyAttempts = &Error{
		Code:    codeTooManyAttempts,
		Message: "too many failed attempts, try again later",
		status:  http.StatusTooManyRequests,
	}

	InvalidRefreshToken = &Error{
		Code:    codeInvalidRefreshToken,
		Message: "invalid or expired refresh token",
		status:  http.StatusUnauthorized,
	}

	// SessionEnded: the access token is still valid but its session was logged
	// out; returned by routes that check the session.
	SessionEnded = &Error{
		Code:    codeSessionEnded,
		Message: "session ended, log in again",
		status:  http.StatusUnauthorized,
	}

	WrongPassword = &Error{
		Code:    codeWrongPassword,
		Message: "current password is incorrect",
		status:  http.StatusBadRequest,
	}

	TooManyRequests = &Error{
		Code:    codeTooManyRequests,
		Message: "too many requests, slow down",
		status:  http.StatusTooManyRequests,
	}

	PayloadTooLarge = &Error{
		Code:    codePayloadTooLarge,
		Message: "request body too large",
		status:  http.StatusRequestEntityTooLarge,
	}

	RouteNotFound = &Error{
		Code:    codeRouteNotFound,
		Message: "no such endpoint",
		status:  http.StatusNotFound,
	}

	WalletNotEmpty = &Error{
		Code:    codeWalletNotEmpty,
		Message: "the user's wallets still hold money",
		status:  http.StatusConflict,
	}

	CannotChangeOwnAccount = &Error{
		Code:    codeCannotChangeOwnAccount,
		Message: "admins can't block or delete their own account",
		status:  http.StatusBadRequest,
	}

	BalanceLimitExceeded = &Error{
		Code:    codeBalanceLimitExceeded,
		Message: "the balance would exceed its maximum",
		status:  http.StatusBadRequest,
	}

	ReceiverNotActive = &Error{
		Code:    codeReceiverNotActive,
		Message: "the receiver's account can't receive money (blocked or not activated)",
		status:  http.StatusConflict,
	}

	TooManyPendingRequests = &Error{
		Code:    codeTooManyPendingRequests,
		Message: "too many requests of this kind waiting for approval",
		status:  http.StatusConflict,
	}

	RequestNotFound = &Error{
		Code:    codeRequestNotFound,
		Message: "request not found",
		status:  http.StatusNotFound,
	}

	RequestNotPending = &Error{
		Code:    codeRequestNotPending,
		Message: "the request was already approved, rejected or cancelled",
		status:  http.StatusConflict,
	}

	GoogleSignInFail = &Error{
		Code:    codeGoogleSignInFail,
		Message: "Google sign-in failed, try again",
		status:  http.StatusUnauthorized,
	}

	// GoogleAccountNotAllowed: a valid Google account, but not one of the admin's.
	GoogleAccountNotAllowed = &Error{
		Code:    codeGoogleAccountNotAllowed,
		Message: "this Google account can't sign in here",
		status:  http.StatusForbidden,
	}

	NotReady = &Error{
		Code:    codeNotReady,
		Message: "service not ready",
		status:  http.StatusServiceUnavailable,
	}
)
