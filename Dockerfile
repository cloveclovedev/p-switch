# One image for web, worker, and export. The subcommand selects the process.

# The CSS is the same on every platform, so this stage runs on the platform of
# the builder. The checksums are those of the release page:
# https://github.com/tailwindlabs/tailwindcss/releases/tag/v4.3.5
FROM --platform=$BUILDPLATFORM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2 AS css
ARG BUILDARCH
ARG TAILWIND_VERSION=v4.3.5
ARG TAILWIND_SHA256_AMD64=bb050edd13f15006d872a9bb1772b908618a8df6806d30bf095cba26a09e640b
ARG TAILWIND_SHA256_ARM64=564dad3028c029b0c69042c66a7a79873ed7289b73fcb7b37973fbf79cb9a32f
# The CLI for musl needs the two libraries.
RUN apk add --no-cache libgcc libstdc++
RUN case "$BUILDARCH" in \
      amd64) arch=x64 sha256="$TAILWIND_SHA256_AMD64" ;; \
      arm64) arch=arm64 sha256="$TAILWIND_SHA256_ARM64" ;; \
      *) echo "no Tailwind CSS checksum for $BUILDARCH" >&2; exit 1 ;; \
    esac \
    && wget -q -O /usr/local/bin/tailwindcss \
      "https://github.com/tailwindlabs/tailwindcss/releases/download/$TAILWIND_VERSION/tailwindcss-linux-$arch-musl" \
    && echo "$sha256  /usr/local/bin/tailwindcss" | sha256sum -c - \
    && chmod +x /usr/local/bin/tailwindcss
WORKDIR /src
COPY internal/ internal/
RUN tailwindcss --input internal/core/page/input.css --output /app.css --minify

FROM --platform=$BUILDPLATFORM golang:1.27@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=css /app.css internal/core/page/static/app.css
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -o /p-switch ./cmd/p-switch

FROM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
# export and the daily dump run pg_dump. Its major version must not be older
# than the one of the server, postgres:18 in compose.yaml and
# deploy/compose.yaml.
RUN apk add --no-cache ca-certificates tzdata postgresql18-client \
    && addgroup -S -g 10001 p-switch \
    && adduser -S -D -H -u 10001 -G p-switch p-switch \
    && mkdir -p /app/config
# The default of -config is relative to this directory.
WORKDIR /app
# The directory above exists, because COPY would create it with the mode 0644.
COPY --chmod=0644 config/p-switch.toml config/p-switch.toml
COPY --from=build /p-switch /usr/local/bin/p-switch
USER p-switch
ENTRYPOINT ["/usr/local/bin/p-switch"]
