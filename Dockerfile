FROM --platform=$BUILDPLATFORM golang:1.26 AS build
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN mkdir -p downloads && \
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
      os="${target%/*}" arch="${target#*/}" && \
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X github.com/axadrn/moin/internal/build.Version=$VERSION" \
        -o "downloads/moin-$os-$arch" ./cmd/moin || exit 1; \
    done && \
    (cd downloads && sha256sum moin-* > SHA256SUMS)
