# syntax=docker/dockerfile:1.10

# --- Estágio 1: Builder ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

# Compilação cruzada nativa: evita emular arm64 no CI
ARG TARGETOS TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN CGO_ENABLED=0 go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath \
    -ldflags="-w -s" \
    -o /out/zenith-herald \
    ./cmd/bot

# --- Estágio 2: Runner (mínimo e não-root) ---
FROM alpine:3.21

RUN apk update && apk upgrade --no-cache && \
    apk add --no-cache ca-certificates tzdata && \
    addgroup -S -g 10001 herald && \
    adduser -S -u 10001 -G herald -H -s /sbin/nologin herald && \
    install -d -o herald -g herald -m 0700 /data

ENV TZ=America/Sao_Paulo \
    DATA_DIR=/data

WORKDIR /app

COPY --from=builder --chown=herald:herald /out/zenith-herald /app/zenith-herald

USER herald:herald

VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["/app/zenith-herald", "-healthcheck"]

ENTRYPOINT ["/app/zenith-herald"]
