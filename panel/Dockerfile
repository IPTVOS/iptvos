# syntax=docker/dockerfile:1
#
# Builds for the machine it runs on: amd64 (Linux, Windows, Intel Macs) or
# arm64 (Apple Silicon Macs, ARM servers). UI and Go are built on the build
# machine and cross-compiled, so `docker build --platform linux/amd64` is fast
# everywhere.
#
# The build context is the repository's root: the panel's module requires the
# root module (replace github.com/IPTVOS/iptvos => ../, the 2.0 stream
# engine's packages). From the root: docker build -f panel/Dockerfile .
# (docker-compose.yml does this). Dockerfile.dockerignore keeps the context to
# the two modules.

# ---- admin UI (React + Vite) ------------------------------------------------
FROM --platform=$BUILDPLATFORM node:24-alpine AS ui
WORKDIR /src/panel/ui
COPY panel/ui/package.json panel/ui/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY panel/ui/ ./
# vite.config.ts writes to ../internal/web/admin_dist
RUN npm run build

# ---- Go binary ---------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.27.3-alpine AS build
ARG VERSION=dev
ARG TARGETARCH
WORKDIR /src/panel
COPY go.mod go.sum /src/
COPY panel/go.mod panel/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
# the root module's packages (internal/engine), then the panel's
COPY internal/ /src/internal/
COPY panel/cmd/ ./cmd/
COPY panel/internal/ ./internal/
COPY --from=ui /src/panel/internal/web/admin_dist ./internal/web/admin_dist
RUN apk add --no-cache python3
COPY panel/scripts/notices.py ./scripts/
COPY panel/scripts/attribution/ ./scripts/attribution/
COPY --from=ui /src/panel/ui/node_modules ./ui/node_modules
RUN python3 scripts/notices.py --prepare-ui
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/iptv-core ./cmd/iptv-core
# Writable data dir (logo cache); a fresh named volume inherits this ownership.
RUN mkdir -p /out/data/logos

# ---- third-party programs of a release (bin/ next to iptv-core) -------------
# amd64: the same pins as deploy/thirdparty.lock (keep them in step); arm64: the same versions for Apple Silicon development.
# Next to /iptv-core, as in a release's bin/ directory.
FROM --platform=$BUILDPLATFORM alpine:3.22 AS thirdparty
ARG TARGETARCH
RUN apk add --no-cache curl
RUN set -e; mkdir -p /out; \
    get() { curl -fsSL --retry 3 -o /tmp/a.tgz "$4"; echo "$2  /tmp/a.tgz" | sha256sum -c - >/dev/null; \
            mkdir -p /tmp/x && tar -C /tmp/x -xzf /tmp/a.tgz "$3" 2>/dev/null && install -m 0755 "/tmp/x/$3" "/out/$1" && rm -rf /tmp/x /tmp/a.tgz; }; \
    case "$TARGETARCH" in \
    amd64) \
      get caddy 5b8cb7faf8726a2028ad96a66e54e6e81e8f361bc6175e5d22bbd997cc5177fb caddy https://github.com/caddyserver/caddy/releases/download/v2.11.9/caddy_2.11.9_linux_amd64.tar.gz ;; \
    arm64) \
      get caddy 5e377cff994fc9362a6fcf695c53f226cfca3a3ef85bd3a3687cf252d6310165 caddy https://github.com/caddyserver/caddy/releases/download/v2.11.9/caddy_2.11.9_linux_arm64.tar.gz ;; \
    *) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac

# Generate notices from the actual two executables in the development image.
FROM build AS attribution
COPY --from=thirdparty /out/caddy /audit/bin/caddy
RUN --mount=type=cache,target=/go/pkg/mod cp /out/iptv-core /audit/bin/ && python3 scripts/notices.py --docker /audit

# ---- main image (development; production runs natively, see deploy/) ---------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/iptv-core /iptv-core
COPY --from=thirdparty /out/ /
COPY LICENSE NOTICE /
COPY --from=attribution /audit/LICENSES /LICENSES
COPY --from=attribution /audit/THIRD-PARTY-NOTICES.md /
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot:nonroot
# 8444: the 2.0 stream engine's control port (ENGINE_LINK_ADDR)
EXPOSE 8080 8444
HEALTHCHECK --interval=10s --timeout=4s --start-period=10s --retries=5 CMD ["/iptv-core", "healthcheck"]
ENTRYPOINT ["/iptv-core"]
