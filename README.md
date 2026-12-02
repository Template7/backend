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
| Repo             | 3     | `internal/db`, `internal/cache` | Storage only (MySQL via gorm, Redis); `db.Transaction` for multi-step writes. |

Errors are `t7Error` values carrying their HTTP status; handlers pass them to `response.Error`,
which writes the JSON error and logs it once.

## Configuration

Settings are read from `config/config.yaml`. Any key can be overridden with an env var:
prefix `T7_`, upper-case, `.` replaced by `_`. Secrets are **not** stored in the config file
and must be provided this way:

| Env var               | Config key           | Note                         |
|:----------------------|:---------------------|:-----------------------------|
| `T7_AUTH_JWTSECRET`   | `auth.jwtSecret`     | required, at least 32 chars  |
| `T7_DB_SQL_PASSWORD`  | `db.sql.password`    |                              |
| `T7_CACHE_PASSWORD`   | `cache.password`     |                              |

Generate a JWT secret with `openssl rand -hex 32`.

Other settings worth knowing:

| Config key                       | Default | Meaning |
|:---------------------------------|:--------|:--------|
| `service.trustedProxies`         | `[]`    | Proxies / load balancers whose `X-Forwarded-For` is trusted. **Set this when running behind a load balancer**, otherwise every request appears to come from the balancer and all clients share one per-IP login limit. |
| `auth.login.maxFailuresPerUser`  | `5`     | Failed logins per username before it is locked for the window (HTTP 429). |
| `auth.login.maxFailuresPerIp`    | `20`    | Failed logins per client IP before that IP is locked for the window. |
| `auth.login.windowMinutes`       | `15`    | Length of the window, starting at the first failure. |

RBAC: the `user` role may call every authenticated `/api/v1` route; `admin` may call everything.
The `operator` role exists in the proto but has no permissions, so it can't be assigned yet.
Role changes are broadcast to other instances over Redis (`casbin:policy-updated`), so every
replica sees new users' roles without a restart.
The `user` policies are generated from the route table at startup (`cmd/app.go`), so a new
route under `/api/v1` needs no policy change.

## API notes

| Topic | Behaviour |
|:------|:----------|
| Tokens | Login returns an `accessToken` (JWT, 10 min, with `jti` and session `sid`) and a `refreshToken`. Send `Authorization: Bearer <accessToken>` (a bare token also works). `POST /api/v1/login/refresh` with the refresh token returns a new pair; each refresh token works once, and replaying an old one ends the session. Sessions expire after 7 days without a refresh (`auth.accessTokenTtlMinutes`, `auth.refreshTokenTtlHours`). |
| Revocation | `POST /api/v1/logout` ends the session. Money and admin routes check the session in Redis on every call, so they refuse the token at once. Other routes only verify the access token, which keeps working until it expires (at most 10 min). Role and account status are always read live, so blocked or deleted users are stopped at once everywhere. |
| Request id | Every response carries `X-Request-Id`, also returned as `requestId` in the body. |
| Amounts | Decimal, as a JSON number or string (`12.5`, `"12.50"`). Up to 2 decimal places for usd/ntd/cny, none for jpy; max 100,000,000,000 per operation. Supported currencies live in `internal/currency`. |
| Idempotency | Deposit, withdraw and transfer accept an optional `Idempotency-Key` header (max 64 chars). A repeat with the same key succeeds without moving money again; reusing a key for a different request returns 422. Keys are kept 24h. |
| History | `GET .../history` returns pages oldest first: `?limit=` (1-200, default 50) and `?cursor=` (the `nextCursor` of the previous page; empty on the last page). |
| Activation | `POST /admin/v1/users/{userId}/activation-code` issues a new code for an account that isn't activated yet. |
| Errors | Numeric codes are stable API (`internal/t7Error/code.go`). New: 1051 receiver wallet not found, 1052 idempotency key reused, 1053 not ready, 1054 invalid refresh token, 1055 session ended. |

## Operations

| Endpoint | Purpose |
|:---------|:--------|
| `GET /healthz` | Liveness: the process is up. Checks nothing else, so a DB outage doesn't restart pods. |
| `GET /readyz`  | Readiness: MySQL and Redis answer within 2s, else 503. |
| `GET /metrics` | Prometheus: `http_request_duration_seconds{method,route,status}` plus Go runtime metrics. **Don't expose it through the public ingress.** |

Every request is logged once (`request`: method, route, status, latency, client IP). Errors are
logged with their internal detail; the detail is never sent to clients.

Tables: the shared tables come from the `common` models. The service creates its own
`idempotency_key` table on startup (gorm AutoMigrate), so its DB user needs `CREATE`/`ALTER`
on the schema, or create the table up front:

```sql
CREATE TABLE idempotency_key (
  user_id      VARCHAR(36) NOT NULL,
  idem_key     VARCHAR(64) NOT NULL,
  request_hash CHAR(64)    NOT NULL,
  created_at   DATETIME(3) NOT NULL,
  PRIMARY KEY (user_id, idem_key),
  KEY idx_idempotency_key_created_at (created_at)
);
```

## Requirements

- Go 1.27.4 or newer (see `GO_VERSION` in `.github/workflows/test.yaml`)
- MySQL and Redis (addresses in `config/config.yaml`)

## Run

```
$ export T7_AUTH_JWTSECRET=$(openssl rand -hex 32)
$ export T7_DB_SQL_PASSWORD=...
$ make build run
```

Swagger UI is served at `/swagger/index.html` when `env: dev`.

## Development

| Command         | What it does                                                    |
|:----------------|:----------------------------------------------------------------|
| `make test`     | Unit, service and end-to-end tests with the race detector. No MySQL or Redis needed: tests use in-memory SQLite (`internal/db/dbtest`) and an in-memory cache (`internal/cache/cachetest`). |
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
$ T7_AUTH_JWTSECRET=$(openssl rand -hex 32) docker compose -f build/docker-compose.yaml up
$ docker push allensyk/template7-backend:latest
```

The image runs as a non-root user and includes `config/`. Mount over `/backend/config` to
replace it; pass secrets as env vars.
