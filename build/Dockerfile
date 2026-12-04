# keep the Go version in sync with .github/workflows/test.yaml
FROM golang:1.27.4-alpine AS builder
ARG PROJECT=backend
ARG COMMIT_HASH=unknown

WORKDIR /$PROJECT
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# docs/ and cmd/wire_gen.go are committed and checked by CI, so nothing is generated here
RUN CGO_ENABLED=0 go build -ldflags="-X 'github.com/Template7/backend/internal.CommitHash=$COMMIT_HASH'" -o /out/backend ./cmd

FROM alpine:3.24

# fixed numeric ids, so Kubernetes can verify runAsNonRoot
RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app
WORKDIR /backend

COPY --from=builder /out/backend ./backend
# config.yaml and rbac_model.conf are read from ./config at startup. Secrets are
# not in the file: pass T7_AUTH_JWTSECRET, T7_DB_POSTGRES_PASSWORD,
# T7_CACHE_PASSWORD as env vars. Mount over /backend/config to replace the defaults.
COPY config ./config

USER 10001:10001
EXPOSE 8080 9090
ENTRYPOINT ["./backend"]
