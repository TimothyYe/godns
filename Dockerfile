# Stage 1: Build the Next.js frontend
FROM oven/bun:1.3.11-alpine AS web-builder
RUN apk add --no-cache libc6-compat
WORKDIR /app
COPY web/package.json web/bun.lock ./web/
WORKDIR /app/web
RUN bun install --frozen-lockfile
COPY web/ .
RUN bun run build

# Stage 2: Build the Go backend
FROM golang:1.27.5-alpine AS go-builder
# --upgrade so the CA bundle is the newest one Alpine ships, not whatever the base image was built with.
RUN apk add --no-cache --upgrade ca-certificates tzdata
ARG VERSION
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY pkg/ ./pkg/
COPY --from=web-builder /app/web/out ./web/out
RUN go generate ./...
RUN CGO_ENABLED=0 \
    GOOS=${TARGETOS} \
    GOARCH=${TARGETARCH} \
    go build \
    -ldflags="-w -s -X main.Version=${VERSION}" \
    -a -installsuffix cgo \
    -o godns \
    ./cmd/godns

# Final stage: only the static binary, the CA bundle and zoneinfo
FROM scratch
COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=go-builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=go-builder /app/godns /godns
# Same UID/GID as distroless's "nonroot" user, so existing config file permissions keep working.
USER 65532:65532
WORKDIR /
ENTRYPOINT ["/godns"]
