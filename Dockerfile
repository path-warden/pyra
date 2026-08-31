# syntax=docker/dockerfile:1.7
# Pin builder and runtime images to versioned releases; dependency versions come
# from go.mod/go.sum and are downloaded before the source tree is copied.
FROM golang:1.25.5-bookworm AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -trimpath -ldflags='-s -w' -o /out/pyra ./cmd/pyra

FROM alpine:3.22.1
COPY --from=builder /out/pyra /usr/local/bin/pyra

RUN apk add --no-cache ca-certificates \
  && mkdir -p /data /run/secrets \
  && chown -R 65532:65532 /data /run/secrets
VOLUME ["/data", "/run/secrets"]
EXPOSE 8080
USER 65532:65532

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget --no-verbose --no-check-certificate --tries=1 --spider https://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/pyra"]
CMD ["serve", "/data", "--http", "--listen", "0.0.0.0:8080", "--tls-cert", "/run/secrets/tls/tls.crt", "--tls-key", "/run/secrets/tls/tls.key", "--auth-token-env", "PYRA_AUTH_TOKEN"]
