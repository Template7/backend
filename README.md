<p>
  <img align="left" src="resource/readme/logo.png">
</p>

# Template7-Backend

[![Licence](https://img.shields.io/github/license/Ileriayo/markdown-badges?style=for-the-badge)](./resource/readme/LICENSE)

Template of REST API server write by go.

[API Document](./resource/api-documentation.pdf)

## Architecture

Three layer architecture design: handler -> service -> repo

<p >
  <img src="resource/readme/architecture.png">
</p>

| Block            | Layer | Package                       | Function                                                              |
|:-----------------|:------|:------------------------------|:----------------------------------------------------------------------|
| Route            | 0     | `cmd/app.go`                  | Registered API endpoints.                                             |
| Middleware       | 0     | `internal/route/middleware`   | Request id, panic recovery, token check, RBAC permission, account status. |
| Handler          | 1     | `internal/route/handler`      | Parse URI and body, call one service, write the response (`internal/route/response`). |
| Service          | 2     | `internal/{auth,user,wallet}` | Business rules: credentials and roles, accounts, money (ownership, balances, history). |
| Repo             | 3     | `internal/db`, `internal/cache` | Storage only (PostgreSQL via gorm, Redis); `db.Transaction` for multi-step writes. Schema in `internal/db/migrations`. |

Errors are `t7Error` values carrying their HTTP status; handlers pass them to `response.Error`,
which writes the JSON error and logs it once.

## Configuration

Settings are read from `config/config.yaml`. Any key can be overridden with an env var:
prefix `T7_`, upper-case, `.` replaced by `_`. Secrets are **not** stored in the config file
and must be provided this way:

| Env var               | Config key           | Note                         |
|:----------------------|:---------------------|:-----------------------------|
| `T7_AUTH_JWTSECRET`          | `auth.jwtSecret`          | required, at least 32 chars; signs new tokens |
| `T7_AUTH_JWTPREVIOUSSECRETS` | `auth.jwtPreviousSecrets` | comma-separated; still verify tokens (rotation) |
| `T7_DB_POSTGRES_PASSWORD`    | `db.postgres.password`    |                              |
| `T7_CACHE_PASSWORD`          | `cache.password`          |                              |

Generate a JWT secret with `openssl rand -hex 32`.

Other settings worth knowing:

| Config key                       | Default | Meaning |
|:---------------------------------|:--------|:--------|
| `service.trustedProxies`         | `[]`    | Proxies / load balancers whose `X-Forwarded-For` is trusted. **Set this when running behind a load balancer**, otherwise every request appears to come from the balancer and all clients share one per-IP login limit. |
| `auth.login.maxFailuresPerUser`  | `5`     | Failed logins per username before it is locked for the window (HTTP 429). |
| `auth.login.maxFailuresPerIp`    | `20`    | Failed logins per client IP before that IP is locked for the window. |
| `auth.login.windowMinutes`       | `15`    | Length of the window, starting at the first failure. |
| `env`                            | `prod`  | `dev` serves Swagger at `/swagger/index.html`. Set `T7_ENV=dev` locally. |
| `service.metricsPort`            | `9090`  | Separate listener for `/metrics`; keep it internal. `0` disables it. |
| `service.nodeId`                 | `-1`    | Snowflake node id (0-1023), unique per replica. `-1` leases a free one from Redis at startup. |
| `service.maxBodyBytes`           | `1 MiB` | Larger request bodies get 413. |
| `rateLimit.*`                    | 60 / 60 / 20 per minute | Money routes per user, token refresh per IP, password/profile changes per user (429 when exceeded). |
| `db.postgres.migrateOnStart`     | `true`  | Apply pending migrations at startup, under an advisory lock (replicas wait for each other). |

**Rotating the JWT secret:** set the new secret as `auth.jwtSecret` and move the old one to
`auth.jwtPreviousSecrets`. Tokens carry the key id (`kid`) they were signed with. Remove the old
secret once its tokens expired (access token lifetime, 10 minutes). Refresh tokens are not affected.

RBAC: the `user` role may call every authenticated `/api/v1` route; `admin` may call everything.
There is exactly one admin, the owner, created once with `create-admin` (see below); every
account created through the API gets the `user` role, and roles can't be changed.
The `operator` role exists in the proto but has no permissions, so it can't be assigned yet.
Role changes are broadcast to other instances over Redis (`casbin:policy-updated`), so every
replica sees new users' roles without a restart.
The `user` policies are generated from the route table at startup (`cmd/app.go`), so a new
route under `/api/v1` needs no policy change.

## API notes

| Topic | Behaviour |
|:------|:----------|
| Tokens | Login returns an `accessToken` (JWT, 10 min, with `jti`, session `sid`, `iss`, `aud`, `kid`) and a `refreshToken`. Send `Authorization: Bearer <accessToken>`; the `Bearer` scheme is required. `POST /api/v1/login/refresh` with the refresh token returns a new pair. A retry with the same refresh token within 30 s (lost response, two tabs) gets the same new pair; presenting an older one ends the session. Sessions expire after 7 days without a refresh, and 30 days after login however often they are refreshed; `refreshExpiresIn` tells how long the session has left (`auth.accessTokenTtlMinutes`, `auth.refreshTokenTtlHours`, `auth.maxSessionDays`). |
| Revocation | `POST /api/v1/logout` ends the session; `POST /api/v1/logout/all` ends all of the caller's sessions; a password change ends all other sessions. Money, account-change and admin routes check the session in Redis on every call, so they refuse the token at once. Other routes only verify the access token, which keeps working until it expires (at most 10 min). Role and account status are always read live, so blocked or deleted users are stopped at once everywhere. |
| Request id | Every response carries `X-Request-Id`, also returned as `requestId` in the body. |
| Amounts | Decimal, as a JSON number or string (`12.5`, `"12.50"`). Up to 2 decimal places for usd/ntd/cny, none for jpy; max 100,000,000,000 per operation. A balance can't pass 999,999,999,999.9999: a deposit or transfer that would is refused (400, code 1063). Supported currencies live in `internal/currency`. |
| Idempotency | Deposit, withdraw and transfer accept an optional `Idempotency-Key` header (max 64 chars). A repeat with the same key succeeds without moving money again; reusing a key for a different request returns 422. Keys are kept 24h. |
| History | `GET .../history` returns pages oldest first: `?limit=` (1-200, default 50) and `?cursor=` (the `nextCursor` of the previous page; empty on the last page). |
| Money | Users withdraw from and transfer between wallets; the receiver's account must be activated (blocked or not yet activated: 409, code 1064). Users can't add money themselves: they request a deposit and the admin approves it (below). The admin can also deposit directly into any wallet: `POST /admin/v1/wallets/{walletId}/deposit`. |
| Deposit requests | `POST /api/v1/wallets/{walletId}/deposit-requests` (`currency`, `amount`, `note`) into one of your wallets creates a `pending` request; nothing moves yet. At most 10 can wait at once (409, code 1065). `GET /api/v1/deposit-requests` lists yours, newest first (`?status=`, `?cursor=`, `?limit=`); `POST /api/v1/deposit-requests/{id}/cancel` withdraws a pending one. The admin lists them with `GET /admin/v1/deposit-requests?status=pending` (also `?userId=`), then `POST .../{id}/approve` (the money is added now, with a wallet history entry and a `wallet.deposit` audit entry naming the request) or `POST .../{id}/reject` with an optional `reason` shown to the user. A request changes once: approving, rejecting or cancelling it again is 409 (code 1067); an unknown id, or someone else's, is 404 (code 1066). An approval refused by the balance limit leaves the request pending. Deleting a user cancels their pending requests. |
| Account | `PUT /api/v1/user/password` (current + new password). |
| Admin | `GET /admin/v1/users` (paged), `PUT /admin/v1/users/{userId}/status` (blocking also ends the user's sessions), `POST /admin/v1/users/{userId}/activation-code` (new code for a not yet activated account). Status changes apply on the user's next request. `DELETE /admin/v1/users/{userId}` is refused while the user's wallets hold money (409, code 1060). The admin can't block or delete their own account (400, code 1061). Ids are UUIDs (v7, so the user list is in creation order); a malformed id is simply not found. |
| Audit log | `GET /admin/v1/audit-log` lists admin actions newest first: who (`actorId`) did what (`action`: `user.create`, `user.delete`, `user.status`, `user.activate`, `user.activationCode`, `wallet.deposit`, `deposit.reject`) to whom (`targetId`: a user, or a wallet for deposits), with the parameters in `detail` (never passwords or codes). Filter with `?actorId=` / `?targetId=`; page with `?limit=` (1-200, default 50) and `?cursor=`. Entries are written in the same transaction as the change, and kept after users are deleted. |
| Limits | Request bodies over 1 MiB get 413; rate limits answer 429 with `Retry-After`. Unknown routes get the JSON error envelope (404, code 1059). |
| Errors | Numeric codes are stable API (`internal/t7Error/code.go`). New: 1051 receiver wallet not found, 1052 idempotency key reused, 1053 not ready, 1054 invalid refresh token, 1055 session ended, 1056 wrong current password, 1057 too many requests, 1058 body too large, 1059 no such endpoint, 1060 wallets not empty, 1061 own account, 1063 balance limit, 1064 receiver not activated, 1065 too many pending deposit requests, 1066 deposit request not found, 1067 deposit request already reviewed. |

## Operations

| Endpoint | Purpose |
|:---------|:--------|
| `GET /healthz` | Liveness: the process is up. Checks nothing else, so a DB outage doesn't restart pods. |
| `GET /readyz`  | Readiness: PostgreSQL and Redis answer within 2s, else 503. |
| `GET :9090/metrics` | Prometheus, on its own port (`service.metricsPort`): `http_request_duration_seconds{method,route,status}` plus Go runtime metrics. |

On SIGINT/SIGTERM the server stops taking connections and gives in-flight requests up to 30s;
requests still running after that are cut off. It then releases its snowflake node id and closes
the Redis and PostgreSQL connections. If a listener fails (e.g. the port is taken) the same
shutdown runs and the process exits with status 1.

Every request is logged once (`request`: method, route, status, latency, client IP). Errors are
logged with their internal detail; the detail is never sent to clients.

Database: the schema lives in `internal/db/migrations/*.sql` (PostgreSQL), applied in file
order and recorded in `schema_migrations`. With `db.postgres.migrateOnStart` the app applies
pending ones at startup, so its DB user needs DDL rights; otherwise run them with a user that
has them before deploying. Add a change as a new numbered file; never edit an applied one.

## Requirements

- Go 1.27.4 or newer (see `GO_VERSION` in `.github/workflows/test.yaml`)
- PostgreSQL 16 and Redis 7 (addresses in `config/config.yaml`; `build/docker-compose.yaml` runs both)

## Run

```
$ export T7_AUTH_JWTSECRET=$(openssl rand -hex 32)
$ export T7_DB_POSTGRES_PASSWORD=...
$ make build run
```

Swagger UI is served at `/swagger/index.html` when `env: dev`.

## Development

| Command         | What it does                                                    |
|:----------------|:----------------------------------------------------------------|
| `make test`     | Unit, service and end-to-end tests with the race detector, always on PostgreSQL: each test gets its own schema built by the migrations. Without settings, a throwaway `postgres:16-alpine` container is started (needs Docker) and Redis is miniredis. Set `T7_TEST_POSTGRES_DSN` (e.g. `postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable`) and `T7_TEST_REDIS_ADDR` (e.g. `localhost:6379`) to use existing servers instead, as CI does. |
| `make lint`     | golangci-lint (`.golangci.yml`).                               |
| `make vulncheck`| govulncheck on the module and the Go standard library.          |
| `make check`    | All of the above, same as CI.                                  |
| `make generate` | Regenerate `cmd/wire_gen.go` (Wire) and `docs/` (Swagger). CI fails if they are out of date. |
| `make build`    | Build `./bin/backend`.                                          |

Tool versions are pinned in the `Makefile`; nothing needs to be installed besides Go.

CI (`.github/workflows/test.yaml`) runs build, vet, tests, the generated-code check, lint and
govulncheck on every pull request and on pushes to `main` and `develop`.

## Docker

```
$ make image
$ T7_AUTH_JWTSECRET=$(openssl rand -hex 32) docker compose -f build/docker-compose.yaml up   # backend + PostgreSQL + Redis
$ docker push allensyk/template7-backend:latest
```

### The admin account

There is one admin, created once per environment with the same binary and config as the server
(it connects to PostgreSQL and Redis, and applies pending migrations if `migrateOnStart`):

```
$ backend create-admin --username <name>                     # prompts for the password twice
$ printf '%s\n' "$PW" | backend create-admin --username <name>  # scripts: first line of stdin
$ docker compose -f build/docker-compose.yaml run --rm -T backend create-admin --username <name> < pw.txt
```

The account is activated at once. The command refuses if an admin already exists, so it never
overwrites the password; change it later with `PUT /api/v1/user/password`.

The image runs as a non-root user and includes `config/`. Mount over `/backend/config` to
replace it; pass secrets as env vars.
