<p>
  <img align="left" src="resource/readme/logo.png">
</p>

# Template7 Backend

[![Release](https://img.shields.io/github/v/release/Template7/backend?style=for-the-badge)](https://github.com/Template7/backend/releases)
[![Docker image](https://img.shields.io/docker/v/allensyk/template7-backend?sort=semver&style=for-the-badge&label=docker)](https://hub.docker.com/r/allensyk/template7-backend)
[![License](https://img.shields.io/github/license/Template7/backend?style=for-the-badge)](./LICENSE)

A multi-currency wallet API in Go: users hold wallets in USD, NTD, JPY and CNY and transfer
money between them; an admin brings money in and out by approving deposit and withdrawal
requests, manages users, and watches a dashboard and an audit log.

Built on Gin, PostgreSQL and Redis, with JWT sessions (refresh-token rotation and reuse
detection), RBAC, rate limits, idempotent money operations, an audit trail, Prometheus
metrics and structured logs.

<br clear="left">

| Repo | What |
|:-----|:-----|
| **backend** (this repo) | The API |
| [frontend](https://github.com/Template7/frontend) | User and admin web apps (React) |
| [deployment](https://github.com/Template7/deployment) | Helm charts for Kubernetes, and logging with Loki and Grafana |
| [protobuf](https://github.com/Template7/protobuf), [common](https://github.com/Template7/common) | Shared types and helpers |

**Contents:** [Quick start](#quick-start) · [API](#api) · [Architecture](#architecture) ·
[Configuration](#configuration) · [The admin account](#the-admin-account) · [Operations](#operations) · [Development](#development) ·
[Releases](#releases)

## Quick start

With Docker, run the API with PostgreSQL and Redis, then create the admin:

```
$ export T7_AUTH_JWTSECRET=$(openssl rand -hex 32)
$ docker compose -f build/docker-compose.yaml up -d --build
$ docker compose -f build/docker-compose.yaml run --rm backend create-admin --username admin
```

The API is on http://localhost:8080, with Swagger UI at http://localhost:8080/swagger/index.html.
Sign in with `POST /api/v1/login/native`. To run the published image instead of building
it, drop `--build` and set `IMAGE_TAG` (e.g. `IMAGE_TAG=v2.0.0`).

## API

- **[API guide](./docs/API.md)**: sign-in and sessions, money rules, deposit and withdrawal
  requests, admin routes, limits and every error code.
- **Swagger**: [`docs/swagger.yaml`](./docs/swagger.yaml), served as Swagger UI at
  `/swagger/index.html` when `env: dev`.

In short: users sign in for a 10-minute access token and a rotating refresh token, see their
wallets and history under `/api/v1/me`, and transfer at once with `POST /api/v1/transfer`.
Money enters or leaves only through the admin, who approves requests under `/admin/v1`.

## Architecture

Three layers: handler -> service -> repo.

<p>
  <img src="resource/readme/architecture.png">
</p>

| Block      | Layer | Package | Function |
|:-----------|:------|:--------|:---------|
| Route      | 0 | `cmd/app.go` | Registers the API endpoints. |
| Middleware | 0 | `internal/route/middleware` | Request id, panic recovery, token check, RBAC permission, account status, rate limits. |
| Handler    | 1 | `internal/route/handler` | Parses the URI and body, calls one service, writes the response (`internal/route/response`). |
| Service    | 2 | `internal/{auth,user,wallet,audit,dashboard}` | Business rules: credentials and sessions, accounts, money (ownership, balances, history, requests), the audit log, the dashboard. |
| Repo       | 3 | `internal/db`, `internal/cache` | Storage only (PostgreSQL via gorm, Redis); `db.Transaction` for multi-step writes. Schema in `internal/db/migrations`. |

Supporting packages: `internal/currency` (supported currencies and their precision),
`internal/idgen` (snowflake ids, with node ids leased from Redis), `internal/t7Error` (error
codes).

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

## The admin account

There is one admin, created once per environment with the same binary and config as the server
(it connects to PostgreSQL and Redis, and applies pending migrations if `migrateOnStart`):

```
$ backend create-admin --username <name>                     # prompts for the password twice
$ printf '%s\n' "$PW" | backend create-admin --username <name>  # scripts: first line of stdin
$ docker compose -f build/docker-compose.yaml run --rm -T backend create-admin --username <name> < pw.txt
```

The account is activated at once. The command refuses if an admin already exists, so it never
overwrites the password; change it later with `PUT /api/v1/me/password`.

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

- Go 1.26 or newer (`go.mod`; CI uses the `GO_VERSION` in `.github/workflows/test.yaml`)
- PostgreSQL 18 and Redis 7 (addresses in `config/config.yaml`; `build/docker-compose.yaml` runs both)

## Run from source

```
$ export T7_AUTH_JWTSECRET=$(openssl rand -hex 32)
$ export T7_DB_POSTGRES_PASSWORD=...
$ make build run
```

Swagger UI is served at `/swagger/index.html` when `env: dev`.

## Development

| Command         | What it does                                                    |
|:----------------|:----------------------------------------------------------------|
| `make test`     | Unit, service and end-to-end tests with the race detector, always on PostgreSQL: each test gets its own schema built by the migrations. Without settings, a throwaway `postgres:18-alpine` container is started (needs Docker) and Redis is miniredis. Set `T7_TEST_POSTGRES_DSN` (e.g. `postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable`) and `T7_TEST_REDIS_ADDR` (e.g. `localhost:6379`) to use existing servers instead, as CI does. |
| `make lint`     | golangci-lint (`.golangci.yml`).                               |
| `make vulncheck`| govulncheck on the module and the Go standard library.          |
| `make check`    | All of the above, same as CI.                                  |
| `make generate` | Regenerate `cmd/wire_gen.go` (Wire) and `docs/` (Swagger). CI fails if they are out of date. |
| `make build`    | Build `./bin/backend`.                                          |

Tool versions are pinned in the `Makefile`; nothing needs to be installed besides Go.

CI (`.github/workflows/test.yaml`) runs build, vet, tests, the generated-code check, lint and
govulncheck on every pull request and on pushes to `main` and `develop`.

## Releases

Publishing a GitHub release (from `main`) runs `.github/workflows/release.yaml`, which builds
the image for linux/amd64 and linux/arm64 and pushes it to Docker Hub as
`allensyk/template7-backend:<release tag>`, `:<commit>` and `:latest`. Changes reach `main`
through a pull request from `develop`. See the [releases](https://github.com/Template7/backend/releases)
for what changed in each version.

To build an image locally instead: `make image` (tags it `allensyk/template7-backend:latest`).

The image runs as a non-root user and includes `config/`. Mount over `/backend/config` to
replace it; pass secrets as env vars.

## License

[MIT](./LICENSE)
