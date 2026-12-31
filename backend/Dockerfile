# UMKM-OS Go API — multi-stage static build with tests in the builder.
FROM golang:1.27-bookworm AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go vet ./... && go test ./...
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/umkm-os-backend . && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/umkm-selftest ./cmd/selftest

FROM debian:bookworm-slim
WORKDIR /app
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 10001 --user-group --create-home appuser \
    && mkdir -p /app/logs /app/aidata /app/backups \
    && chown -R 10001:10001 /app
COPY --from=builder /out/umkm-os-backend /usr/local/bin/umkm-os-backend
COPY --from=builder /out/umkm-selftest /usr/local/bin/umkm-selftest
USER 10001:10001
ENV PORT=8080 \
    LOG_DIR=/app/logs \
    AI_DATA_DIR=/app/aidata \
    BACKUP_DIR=/app/backups \
    TZ=Asia/Jakarta \
    GOMAXPROCS=1 \
    GOMEMLIMIT=640MiB
EXPOSE 8080
HEALTHCHECK --interval=60s --timeout=5s --start-period=30s --retries=3 \
    CMD curl --fail --silent --show-error http://127.0.0.1:8080/health || exit 1
STOPSIGNAL SIGTERM
ENTRYPOINT ["umkm-os-backend"]
