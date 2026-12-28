# syntax=docker/dockerfile:1.7

# ---- Stage 1: build the embedded React dashboard -------------------------
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend

WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY frontend/ ./
# Vite writes to ../internal/ui/dist (relative to /src/frontend).
RUN mkdir -p /src/internal/ui/dist && npm run build

# ---- Stage 2: build a static Go binary ------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend

ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
# Replace any committed local dashboard assets with the freshly built bundle.
RUN rm -rf ./internal/ui/dist && mkdir -p ./internal/ui/dist
COPY --from=frontend /src/internal/ui/dist ./internal/ui/dist

RUN GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-$(go env GOARCH)} \
    go build -trimpath -ldflags="-s -w" -o /out/querion ./cmd/querion

# ---- Stage 3: minimal runtime image ---------------------------------------
FROM alpine:3.21 AS runtime

LABEL org.opencontainers.image.title="Querion" \
      org.opencontainers.image.description="Local PostgreSQL and OpenSearch connection manager with MCP, CLI, TUI, and embedded web dashboard" \
      org.opencontainers.image.source="https://github.com/ghrushneshr25/querion" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.vendor="Querion"

# ca-certificates is required for HTTPS targets (OpenSearch, AWS SigV4; etc).
# AWS CLI v2 and the Session Manager plugin are runtime dependencies for AWS
# SSM port-forward tunnels.
RUN apk add --no-cache ca-certificates aws-cli aws-session-manager-plugin \
    && addgroup -S -g 10001 querion \
    && adduser -S -D -H -u 10001 -G querion -h /home/querion querion \
    && mkdir -p /home/querion/.querion /home/querion/.aws \
    && chmod 700 /home/querion/.querion /home/querion/.aws \
    && chown -R querion:querion /home/querion

# Trust the embedded Amazon RDS regional CA bundle by default so connections
# that leave "CA source / bundle" at "system" verify RDS certificates over
# direct or SSM-tunneled endpoints. Alpine's update-ca-certificates requires
# one certificate per file, so split the multi-cert bundle.
COPY internal/certs/aws-rds-global-bundle.pem /tmp/aws-rds-global-bundle.pem
RUN awk '/-----BEGIN CERTIFICATE-----/{n++} n{print > ("/usr/local/share/ca-certificates/aws-rds-" sprintf("%03d", n) ".crt")}' /tmp/aws-rds-global-bundle.pem \
    && update-ca-certificates \
    && rm -f /tmp/aws-rds-global-bundle.pem

COPY --from=backend /out/querion /usr/local/bin/querion

ENV HOME=/home/querion \
    QUERION_EDITION=personal \
    QUERION_PERSONAL_AUTH=none \
    QUERION_PERSONAL_AUTH_FILE=/home/querion/.querion/personal-auth.json

WORKDIR /home/querion
USER querion
VOLUME ["/home/querion/.querion"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["/usr/local/bin/querion"]
CMD ["ui", "--host", "0.0.0.0", "--port", "8080", "--no-open"]
