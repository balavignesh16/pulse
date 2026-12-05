# syntax=docker/dockerfile:1

# Stage 1a: Pinned Node 24 frontend build
FROM node:24.11-alpine3.21 AS web-builder

WORKDIR /web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# Stage 1b: Reproducible Go build with pinned Go and Alpine versions
FROM golang:1.24.5-alpine3.21 AS builder

WORKDIR /workspace

# Download and verify pinned dependencies before copying source for layer caching
COPY go.mod go.sum ./
RUN go mod download && go mod verify

# Copy modular Go source
COPY src/ ./src/

# Build static, reproducible binary
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pulse ./src/cmd/pulse

# Stage 2: Minimal non-root runtime image
FROM alpine:3.21 AS runtime

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S pulse \
    && adduser -S -G pulse pulse

WORKDIR /app

COPY --from=builder /out/pulse /usr/local/bin/pulse
COPY --from=web-builder /web/dist ./web/dist

ENV PULSE_ENV=production \
    PULSE_HTTP_ADDR=:8080 \
    PULSE_LOG_LEVEL=info \
    PULSE_LOG_FORMAT=json \
    PULSE_SHUTDOWN_TIMEOUT=10s \
    PULSE_DB_CONNECT_TIMEOUT=30s

USER pulse

EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/pulse", "-healthcheck"]

ENTRYPOINT ["/usr/local/bin/pulse"]
