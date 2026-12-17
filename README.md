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
[Configuration](#configuration) · [The admin account](#the-admin-account) ·
[Operations](#operations) · [Development](#development) · [Releases](#releases)

## Quick start

With Docker, run the API with PostgreSQL and Redis, then create the admin:

```
$ export T7_AUTH_JWTSECRET=$(openssl rand -hex 32)
$ docker compose -f build/docker-compose.yaml up -d --build
$ docker compose -f build/docker-compose.yaml run --rm backend create-admin --username admin
```

The API is on http://localhost:8080, with Swagger UI at http://localhost:8080/swagger/index.html.
To run the published image instead of building it, drop `--build` and set `IMAGE_TAG`
(e.g. `IMAGE_TAG=v2.0.0`).

## API

- **[API guide](./docs/API.md)**: how sign-in, money, requests, the admin routes and the
  limits behave, and every error code.
- **Swagger**: [`docs/swagger.yaml`](./docs/swagger.yaml) for every route, served as Swagger UI
  at `/swagger/index.html` when `env: dev`.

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

## Configuration

Settings are in [`config/config.yaml`](./config/config.yaml), with comments on the ones that
need them. Any key can be overridden by an env var: prefix `T7_`, upper-case, `.` replaced by
`_` (`db.postgres.host` → `T7_DB_POSTGRES_HOST`). Secrets are never in the file; pass them as env vars:

- `T7_AUTH_JWTSECRET`: required, at least 32 characters (`openssl rand -hex 32`)
- `T7_DB_POSTGRES_PASSWORD`, `T7_CACHE_PASSWORD`

Set `T7_ENV=dev` locally to serve Swagger UI. Behind a load balancer, set
`service.trustedProxies`.

## The admin account

There is one admin, the owner. Create it once per environment with the same binary and config
as the server (it refuses if an admin already exists):

```
$ backend create-admin --username <name>
```

Every account created through the API is a plain user.

The admin signs in with Google only; the password login refuses the account. To set it up:

1. In the [Google Cloud console](https://console.cloud.google.com/auth/clients), create an OAuth
   client of type **Web application**. Add the admin app's address, with a trailing slash, as an
   authorized redirect URI (in development `http://localhost:5181/`), and `http://localhost:8765/` for
   [`template7-cli login`](https://github.com/Template7/cli-tool). The client secret isn't used.
2. Set `T7_AUTH_GOOGLE_CLIENTID` to the client id, and `T7_AUTH_GOOGLE_ADMINEMAILS` to the Gmail
   or Google Workspace addresses that may sign in, comma separated. All of them share the one
   admin account; the log says which one signed in.

Until both are set, nobody can sign in as the admin. Removing an address stops new sign-ins, but
sessions already open last until they expire or the admin calls `POST /api/v1/logout/all`.

## Operations

- `GET /healthz`: liveness. `GET /readyz`: PostgreSQL and Redis answer, else 503.
- `GET :9090/metrics`: Prometheus metrics, on a separate port; keep it internal.
- Migrations (`internal/db/migrations`) are applied at startup by default. Add a change as a
  new numbered file; never edit an applied one.

## Development

Needs Go 1.26 or newer, and Docker for the tests (or set `T7_TEST_POSTGRES_DSN` and
`T7_TEST_REDIS_ADDR` to use existing servers, as CI does). Tool versions are pinned in the
`Makefile`.

| Command | What it does |
|:--------|:-------------|
| `make build run` | Build `./bin/backend` and run it (needs PostgreSQL 18 and Redis 7, and the secrets above). |
| `make test` | All tests with the race detector, on a real PostgreSQL. |
| `make check` | What CI runs: tests, golangci-lint and govulncheck. |
| `make generate` | Regenerate `cmd/wire_gen.go` (Wire) and `docs/` (Swagger); CI fails if they are stale. |

## Releases

Changes reach `main` through a pull request from `develop`. Publishing a GitHub release from
`main` builds the image (linux/amd64 and arm64) and pushes it to Docker Hub as
`allensyk/template7-backend:<tag>`, `:<commit>` and `:latest`. See the
[releases](https://github.com/Template7/backend/releases) for what changed.

## License

[MIT](./LICENSE)
