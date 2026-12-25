FROM golang:1.23-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/modex-cloud ./cmd/modex-cloud
COPY internal/cloud ./internal/cloud
COPY internal/hoststate ./internal/hoststate
COPY internal/relayproto ./internal/relayproto
COPY internal/version ./internal/version

ARG VERSION=dev
ARG COMMIT=unknown

RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/warmdev/modex/internal/version.Version=${VERSION} -X github.com/warmdev/modex/internal/version.Commit=${COMMIT}" \
    -o /out/modex-cloud ./cmd/modex-cloud

FROM alpine:3.21

RUN apk add --no-cache ca-certificates \
    && addgroup -g 10001 -S modex-cloud \
    && adduser -u 10001 -S -G modex-cloud -h /var/lib/modex-cloud -s /sbin/nologin modex-cloud \
    && mkdir -p /var/lib/modex-cloud \
    && chown -R 10001:10001 /var/lib/modex-cloud \
    && chmod 0700 /var/lib/modex-cloud

COPY --from=builder /out/modex-cloud /usr/local/bin/modex-cloud

VOLUME ["/var/lib/modex-cloud"]

USER 10001:10001

ENTRYPOINT ["/usr/local/bin/modex-cloud"]
CMD ["serve", "--state-dir", "/var/lib/modex-cloud", "--listen=", "--plain-listen", "127.0.0.1:8443"]
