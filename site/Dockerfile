FROM --platform=$BUILDPLATFORM golang:1.26 AS build
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags "-X github.com/axadrn/moin/internal/build.Version=$VERSION" \
      -o site ./site/cmd/site

FROM alpine:3.24
WORKDIR /app
RUN apk add --no-cache ca-certificates
ENV APP_ENV=production
ENV APP_URL=https://moin.run
COPY --from=build /app/site .
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --start-interval=2s --retries=3 CMD wget -qO- http://127.0.0.1:8090/healthz >/dev/null || exit 1
CMD ["./site"]
