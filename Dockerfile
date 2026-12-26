FROM --platform=$BUILDPLATFORM golang:1.26 AS build
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

WORKDIR /app/cloud

ARG VERSION=dev
RUN mkdir -p downloads && \
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
      os="${target%/*}" arch="${target#*/}" && \
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X github.com/axadrn/moin/internal/build.Version=$VERSION" \
        -o "downloads/moin-$os-$arch" ../cmd/moin || exit 1; \
    done && \
    (cd downloads && sha256sum moin-* > SHA256SUMS)

ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/axadrn/moin/internal/build.Version=$VERSION" \
      -o cloud ./cmd/cloud

FROM alpine:3.24
WORKDIR /app
RUN apk add --no-cache ca-certificates
ENV APP_ENV=production
COPY --from=build /app/cloud/cloud .
COPY --from=build /app/cloud/downloads ./downloads
COPY cloud/deploy /deploy
RUN mv /deploy/.env.example /deploy/env.example
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --start-interval=2s --retries=3 CMD wget -qO- http://127.0.0.1:8090/healthz >/dev/null || exit 1
CMD ["./cloud"]
