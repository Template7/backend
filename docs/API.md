# API guide

How the API behaves. For every route, its parameters and responses, see the Swagger spec
([`swagger.yaml`](./swagger.yaml)), served as Swagger UI at `/swagger/index.html` when
`env: dev`. Swagger groups the routes as **Auth**, **User** (`/api/v1`) and **Admin** (`/admin/v1`).

- [Responses](#responses)
- [Sign-in and sessions](#sign-in-and-sessions)
- [Your account](#your-account)
- [Money](#money)
- [Deposit and withdrawal requests](#deposit-and-withdrawal-requests)
- [Admin](#admin)
- [Limits](#limits)
- [Error codes](#error-codes)

## Responses

Every response is JSON with `code` (3000 on success), `message` and `requestId`, plus `data`
when there is any. The request id is also sent as the `X-Request-Id` header; it finds the
request in the logs. Unknown routes get the same envelope (404, code 1059).

Ids are UUIDs: users and wallets use v7, so lists by id are in creation order. A malformed
id is simply not found. History entries and wallet requests use numeric (snowflake) ids.

Paged lists take `?limit=` (1-200, default 50) and `?cursor=`, the `nextCursor` of the
previous page; `nextCursor` is empty on the last page.

## Sign-in and sessions

**Tokens.** `POST /api/v1/login/native` returns an `accessToken` (a JWT valid 10 minutes,
with `jti`, session `sid`, `iss`, `aud` and `kid`) and a `refreshToken`. Send
`Authorization: Bearer <accessToken>`; the `Bearer` scheme is required.

**The admin** signs in with Google only; `login/native` refuses the account like a wrong
password. `GET /api/v1/login/google` returns the OAuth `clientId` to ask Google for an ID token
with, and `POST /api/v1/login/google` with that `idToken` returns the same token pair. Only the
accounts in `auth.google.adminEmails` are accepted (others: 403, code 1069), and each ID token
works once (again, or invalid: 401, code 1068).

**Refresh.** `POST /api/v1/login/refresh` with the refresh token returns a new pair, and the
old refresh token stops working. A retry with the same refresh token within 30 s (a lost
response, two tabs) gets the same new pair; presenting an older one ends the session.

**Session length.** A session expires after 30 minutes without a refresh, and 24 hours after
login however often it is refreshed. `refreshExpiresIn` says how long it has left
(`auth.accessTokenTtlMinutes`, `auth.sessionIdleMinutes`, `auth.sessionMaxHours`).

**Ending sessions.** `POST /api/v1/logout` ends the current session, `POST /api/v1/logout/all`
all of the caller's sessions, and a password change all *other* sessions. Money, account and
admin routes check the session in Redis on every call, so they refuse the token at once.
Other routes only verify the access token, which keeps working until it expires (at most 10
minutes). Role and account status are always read live, so blocked or deleted users are
stopped at once everywhere.

**Failed logins.** Within 15 minutes, after 5 failed logins for a username from one IP, 20
from one IP for any usernames, or 50 for a username from IPs it hasn't logged in from in
the last 30 days, further attempts get 429 (code 1050) until the window ends
(`auth.login.*`). An IP the account logged in from recently is not affected by failures
from elsewhere, so the account can't be locked out of it. A blocked account is refused with 403 (code 1045),
but only after a correct password, so a wrong password can't reveal the account's status.

## Your account

Everything about the caller's own account is under `/api/v1/me`:

| Route | |
|:------|:--|
| `GET /api/v1/me` | Profile: user id, nickname, email, role, status |
| `PUT /api/v1/me` | Change `nickname` |
| `PUT /api/v1/me/password` | Change the password (current + new, 8-72 bytes) |
| `GET /api/v1/me/wallets` | Your wallets and balances |
| `GET /api/v1/me/{kind}-requests` | Your deposit or withdrawal requests (below) |

A single wallet is `GET /api/v1/wallets/{walletId}`, and its history
`GET /api/v1/wallets/{walletId}/history` (oldest first, or newest first with `?order=desc`;
paged with `?cursor=` and `?limit=`), optionally for one currency:
`.../currencies/{currency}/history`. Someone else's wallet is not found.

## Money

**Amounts** are decimals, sent as a JSON number or string (`12.5`, `"12.50"`). usd, ntd and
cny allow 2 decimal places, jpy none (`internal/currency`). One operation moves at most
100,000,000,000. A balance can't pass 999,999,999,999.9999: a deposit or transfer that would
is refused (400, code 1063).

**Transfers.** `POST /api/v1/transfer` moves money at once from one of your wallets to any
wallet. The receiver's account must be activated (blocked or not yet activated: 409,
code 1064).

**Money in and out.** Only the admin brings money in or takes it out: users ask for a deposit
or withdrawal and the admin approves it (next section). The admin can also deposit directly
into any wallet: `POST /admin/v1/wallets/{walletId}/deposit`.

**Idempotency.** Transfers and the admin's direct deposit accept an optional
`Idempotency-Key` header (max 64 characters). A repeat with the same key succeeds without
moving money again; reusing a key for a different request returns 422 (code 1052). Keys are
kept 24 hours.

## Deposit and withdrawal requests

Both kinds work the same way: replace `{kind}` with `deposit` or `withdraw`.

| Step | Route |
|:-----|:------|
| The user asks | `POST /api/v1/wallets/{walletId}/{kind}-requests` with `currency`, `amount`, `note`, on one of their wallets. The request is `pending`; nothing moves yet. |
| The user lists or cancels | `GET /api/v1/me/{kind}-requests` (newest first; `?status=`, paged); `POST /api/v1/me/{kind}-requests/{id}/cancel` |
| The admin lists | `GET /admin/v1/{kind}-requests?status=pending` (also `?userId=`) |
| The admin approves | `POST /admin/v1/{kind}-requests/{id}/approve`: the money moves now |
| The admin rejects | `POST /admin/v1/{kind}-requests/{id}/reject` with an optional `reason`, shown to the user |

- A withdrawal over the current balance is refused at once (400, code 1047).
- At most 10 requests of each kind can wait at once (409, code 1065).
- The balance is checked again at approval. If the user spent the money meanwhile, or a
  deposit would pass the balance limit, the approval is refused and the request stays pending.
- Approval writes a wallet history entry, sets `historyId` on the request, and adds a
  `wallet.deposit` / `wallet.withdraw` audit entry naming the request.
- A request changes once: approving, rejecting or cancelling it again is 409 (code 1067). An
  unknown id, someone else's, or one of the other kind is 404 (code 1066).
- Deleting a user cancels their pending requests.

## Admin

There is one admin, the owner (see the README). Admin routes are under `/admin/v1`; users get
403 from all of them.

| Route | |
|:------|:--|
| `GET /admin/v1/users` | All users, paged |
| `POST /admin/v1/users` | Create a user (role `user`); returns a one-time activation code |
| `POST /admin/v1/users/{userId}/activate` | Activate with the code |
| `POST /admin/v1/users/{userId}/activation-code` | A new code for an account not yet activated |
| `PUT /admin/v1/users/{userId}/status` | `activated`, `initialized` or `blocked`; blocking also ends the user's sessions. Applies on the user's next request. |
| `DELETE /admin/v1/users/{userId}` | Refused while the user's wallets hold money (409, code 1060) |
| `GET /admin/v1/users/{userId}/wallets` | The user's wallets and balances (empty for an unknown user) |
| `GET /admin/v1/wallets/{walletId}/history` | Any wallet's history, oldest first (or `?order=desc`), paged; 404 for an unknown wallet |

The admin account can't be blocked, deleted or have its status changed (400, code 1061).

**Audit log.** `GET /admin/v1/audit-log` lists admin actions, newest first: who (`actorId`) did
what (`action`) to whom (`targetId`: a user, or a wallet for money actions), with the
parameters in `detail` (never passwords or codes). Actions: `user.create`, `user.delete`,
`user.status`, `user.activate`, `user.activationCode`, `wallet.deposit`, `wallet.withdraw`,
`deposit.reject`, `withdraw.reject`. Filter with `?actorId=` / `?targetId=`; paged. Entries
are written in the same transaction as the change, and kept after users are deleted.

**Dashboard.**
- `GET /admin/v1/dashboard/summary`: users by status (admins not counted), money held per
  currency (`count`: wallets holding some), pending deposit and withdrawal requests per
  currency, and today's activity.
- `GET /admin/v1/dashboard/activity?days=7` (1-90): new users, and the count and amount of
  deposits, withdrawals and transfers per currency, for each UTC day, oldest first and today
  last. Days without activity are included.

## Limits

| Limit | Default | When exceeded |
|:------|:--------|:--------------|
| Money routes | 60 per minute per user | 429 with `Retry-After` |
| Admin sign-in with Google | 20 per minute per IP | 429 with `Retry-After` |
| Token refresh | 60 per minute per IP | 429 with `Retry-After` |
| Password and profile changes | 20 per minute per user | 429 with `Retry-After` |
| Request body | 1 MiB | 413 |

The rate limits are set with `rateLimit.*` and the body size with `service.maxBodyBytes`.

## Error codes

Codes are stable API: they never change meaning, and retired codes are not reused
(`internal/t7Error/code.go`). The message is for developers; show your own text to users.

| Code | HTTP | Name | Message |
|:-----|:-----|:-----|:--------|
| 1025 | 400 | `InvalidBody` | invalid body |
| 1027 | 500 | `DbOperationFail` | db operation fail |
| 1031 | 500 | `HashFail` | Hash fail |
| 1032 | 404 | `UserNotfound` | user not found |
| 1033 | 409 | `UserAlreadyExist` | user already exist |
| 1034 | 401 | `SignInFail` | Invalid user name or password |
| 1036 | 400 | `IncorrectVerifyCode` | incorrect verify code |
| 1037 | 500 | `RedisOperationFail` | redis operation fail |
| 1038 | 500 | `TokenSignFail` | token sign fail |
| 1039 | 401 | `TokenAssertionFail` | token assertion fail |
| 1040 | 401 | `InvalidToken` | invalid token |
| 1042 | 404 | `WalletNotFound` | wallet not found |
| 1044 | 403 | `UserHasNoRole` | user has no role |
| 1045 | 403 | `BlockedAccount` | blocked account |
| 1046 | 500 | `Unknown` | unknown |
| 1047 | 400 | `InsufficientBalance` | insufficient balance |
| 1048 | 403 | `Forbidden` | permission denied |
| 1049 | 403 | `AccountNotActivated` | account not activated |
| 1050 | 429 | `TooManyAttempts` | too many failed attempts, try again later |
| 1051 | 404 | `ReceiverWalletNotFound` | receiver wallet not found |
| 1052 | 422 | `IdempotencyKeyReused` | idempotency key was already used for a different request |
| 1053 | 503 | `NotReady` | service not ready |
| 1054 | 401 | `InvalidRefreshToken` | invalid or expired refresh token |
| 1055 | 401 | `SessionEnded` | session ended, log in again |
| 1056 | 400 | `WrongPassword` | current password is incorrect |
| 1057 | 429 | `TooManyRequests` | too many requests, slow down |
| 1058 | 413 | `PayloadTooLarge` | request body too large |
| 1059 | 404 | `RouteNotFound` | no such endpoint |
| 1060 | 409 | `WalletNotEmpty` | the user's wallets still hold money |
| 1061 | 400 | `CannotChangeAdmin` | the admin account can't be blocked or deleted |
| 1063 | 400 | `BalanceLimitExceeded` | the balance would exceed its maximum |
| 1064 | 409 | `ReceiverNotActive` | the receiver's account can't receive money (blocked or not activated) |
| 1065 | 409 | `TooManyPendingRequests` | too many requests of this kind waiting for approval |
| 1066 | 404 | `RequestNotFound` | request not found |
| 1067 | 409 | `RequestNotPending` | the request was already approved, rejected or cancelled |
| 1068 | 401 | `GoogleSignInFail` | Google sign-in failed, try again |
| 1069 | 403 | `GoogleAccountNotAllowed` | this Google account can't sign in here |
