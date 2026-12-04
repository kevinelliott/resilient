# Stage 1: Build the React web frontend
FROM node:22-alpine AS frontend-builder
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build the Go backend daemon and CLI
FROM golang:1.26-alpine AS backend-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Build static binaries to avoid C library dependencies
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/bin/vaultd ./cmd/vaultd
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app/bin/vault ./cmd/vault

# Stage 3: Create the final minimal production image
FROM alpine:latest
WORKDIR /app

# Install root certs for HTTPS egress
RUN apk add --no-cache ca-certificates

# Copy compiled frontend assets
COPY --from=frontend-builder /app/web/dist ./web/dist

# Copy the binaries to PATH
COPY --from=backend-builder /app/bin/vaultd /usr/local/bin/vaultd
COPY --from=backend-builder /app/bin/vault /usr/local/bin/vault

RUN mkdir -p /app/data/cas

# Persistent volume mount point for SQLite DB and CAS chunks
VOLUME /app/data

# API/Web UI & Kademlia DHT / P2P Swarm ports
EXPOSE 8080 4001/tcp 4001/udp

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/api/health || exit 1

# Bind API to 0.0.0.0 inside container and persist data under /app/data
ENTRYPOINT ["vaultd"]
CMD ["-api-host", "0.0.0.0", "-db", "/app/data/vault.db", "-cas-dir", "/app/data/cas", "-web-dir", "/app/web/dist"]
