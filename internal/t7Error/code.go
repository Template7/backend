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
)

const (
	typeAuth Type = iota + 32
	typeInvalidData
	typeDb
	typeRedis
	_ // retired: typeNetwork
	typeOther
)

var (
	Unknown = &Error{
		Code:    codeUnknown,
		Message: "unknown",
		Type:    typeOther,
		status:  http.StatusInternalServerError,
	}

	BlockedAccount = &Error{
		Code:    codeBlockedAccount,
		Message: "blocked account",
		Type:    typeAuth,
		status:  http.StatusForbidden,
	}

	UserHasNoRole = &Error{
		Code:    codeUserHasNoRole,
		Message: "user has no role",
		Type:    typeAuth,
		status:  http.StatusForbidden,
	}

	InvalidBody = &Error{
		Code:    codeInvalidBody,
		Message: "invalid body",
		Type:    typeInvalidData,
		status:  http.StatusBadRequest,
	}

	DbOperationFail = &Error{
		Code:    codeDbOperationFail,
		Message: "db operation fail",
		Type:    typeDb,
		status:  http.StatusInternalServerError,
	}

	HashFail = &Error{
		Code:    codeHashFail,
		Message: "Hash fail",
		Type:    typeAuth,
		status:  http.StatusInternalServerError,
	}

	UserNotfound = &Error{
		Code:    codeUserNotfound,
		Message: "user not found",
		Type:    typeInvalidData,
		status:  http.StatusNotFound,
	}
	UserAlreadyExist = &Error{
		Code:    codeUserAlreadyExist,
		Message: "user already exist",
		Type:    typeInvalidData,
		status:  http.StatusConflict,
	}
	SignInFail = &Error{
		Code:    codeSignInFail,
		Message: "Invalid user name or password",
		Type:    typeInvalidData,
		status:  http.StatusUnauthorized,
	}

	IncorrectVerifyCode = &Error{
		Code:    codeIncorrectVerifyCode,
		Message: "incorrect verify code",
		Type:    typeInvalidData,
		status:  http.StatusBadRequest,
	}

	RedisOperationFail = &Error{
		Code:    codeRedisOperationFail,
		Message: "redis operation fail",
		Type:    typeRedis,
		status:  http.StatusInternalServerError,
	}

	TokenSignFail = &Error{
		Code:    codeTokenSignFail,
		Message: "token sign fail",
		Type:    typeAuth,
		status:  http.StatusInternalServerError,
	}
	TokenAssertionFail = &Error{
		Code:    codeTokenAssertionFail,
		Message: "token assertion fail",
		Type:    typeInvalidData,
		status:  http.StatusUnauthorized,
	}
	InvalidToken = &Error{
		Code:    codeInvalidToken,
		Message: "invalid token",
		Type:    typeAuth,
		status:  http.StatusUnauthorized,
	}

	WalletNotFound = &Error{
		Code:    codeWalletNotFound,
		Message: "wallet not found",
		Type:    typeDb,
		status:  http.StatusNotFound,
	}
	ReceiverWalletNotFound = &Error{
		Code:    codeReceiverWalletNotFound,
		Message: "receiver wallet not found",
		Type:    typeDb,
		status:  http.StatusNotFound,
	}

	InsufficientBalance = &Error{
		Code:    codeInsufficientBalance,
		Message: "insufficient balance",
		Type:    typeInvalidData,
		status:  http.StatusBadRequest,
	}

	IdempotencyKeyReused = &Error{
		Code:    codeIdempotencyKeyReused,
		Message: "idempotency key was already used for a different request",
		Type:    typeInvalidData,
		status:  http.StatusUnprocessableEntity,
	}

	Forbidden = &Error{
		Code:    codeForbidden,
		Message: "permission denied",
		Type:    typeAuth,
		status:  http.StatusForbidden,
	}

	AccountNotActivated = &Error{
		Code:    codeAccountNotActivated,
		Message: "account not activated",
		Type:    typeAuth,
		status:  http.StatusForbidden,
	}

	TooManyAttempts = &Error{
		Code:    codeTooManyAttempts,
		Message: "too many failed attempts, try again later",
		Type:    typeAuth,
		status:  http.StatusTooManyRequests,
	}

	InvalidRefreshToken = &Error{
		Code:    codeInvalidRefreshToken,
		Message: "invalid or expired refresh token",
		Type:    typeAuth,
		status:  http.StatusUnauthorized,
	}

	// SessionEnded: the access token is still valid but its session was logged
	// out; returned by routes that check the session.
	SessionEnded = &Error{
		Code:    codeSessionEnded,
		Message: "session ended, log in again",
		Type:    typeAuth,
		status:  http.StatusUnauthorized,
	}

	NotReady = &Error{
		Code:    codeNotReady,
		Message: "service not ready",
		Type:    typeOther,
		status:  http.StatusServiceUnavailable,
	}
)
