# keep the Go version in sync with .github/workflows/test.yaml
FROM golang:1.27.4-alpine AS builder
ARG PROJECT=backend
ARG COMMIT_HASH=unknown

WORKDIR /$PROJECT
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# regenerate swagger document and dependency injection (pinned tool versions)
RUN go run github.com/swaggo/swag/cmd/swag@v1.16.4 init -g ./cmd/main.go -q
RUN go run github.com/google/wire/cmd/wire@v0.7.0 gen ./cmd

RUN CGO_ENABLED=0 go build -ldflags="-X 'github.com/Template7/backend/internal.CommitHash=$COMMIT_HASH'" -o /out/backend ./cmd

FROM alpine:3.22

RUN addgroup -S app && adduser -S -G app app
WORKDIR /backend

COPY --from=builder /out/backend ./backend
# config.yaml and rbac_model.conf are read from ./config at startup. Secrets are
# not in the file: pass T7_AUTH_JWTSECRET, T7_DB_SQL_PASSWORD, T7_CACHE_PASSWORD
# as env vars. Mount over /backend/config to replace the defaults.
COPY config ./config

USER app
EXPOSE 8080
ENTRYPOINT ["./backend"]
