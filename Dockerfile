# syntax=docker/dockerfile:1
#
# dailyworktime: one Go binary (API + embedded Angular build) with headless
# Chromium for the PNGs and Tesseract for the OCR. Multi-arch (linux/amd64,
# linux/arm64): the web and Go stages run on the build platform and Go
# cross-compiles, so only the final stage runs under emulation.
#
#   docker buildx build --platform linux/arm64 --build-arg VERSION=v0.4.0 -t dailyworktime .

# --- Angular build -----------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:26.15.1-slim AS web
ENV NG_CLI_ANALYTICS=false \
    NPM_CONFIG_UPDATE_NOTIFIER=false
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
# The lockfile is generated on Windows and lists only that platform's optional
# native packages: complete it for Linux (no install) before npm ci.
RUN npm install --package-lock-only --ignore-scripts --no-audit --no-fund \
 && npm ci --no-audit --no-fund
COPY web/ ./
# Production build (angular.json: sourceMap false) into ../internal/webui/dist;
# fail if a source map slipped in anyway.
RUN npm run build \
 && test -f ../internal/webui/dist/browser/index.html \
 && test -z "$(find ../internal/webui/dist -name '*.map')"

# --- Go build ----------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/dailyworktime ./cmd/dailyworktime

# --- Runtime -----------------------------------------------------------------
# Debian 13 (trixie): its security team still ships Chromium updates.
FROM debian:trixie-slim
# Chromium (render), Tesseract with Spanish data (TEXT_READER=ocr), fonts with
# accents (DejaVu, Liberation) and basic emoji (Noto Color Emoji), tzdata for
# the rules' time zone and CA certificates for the outgoing HTTPS calls.
# Then an unprivileged user and the storage directory; last, the shells,
# Perl and the package manager tools are removed so the image has nothing to
# run but the app, Chromium and Tesseract (dpkg's status file stays for the
# vulnerability scanners). This must stay the last RUN: nothing can run after it.
# Changing this build-arg (CI passes the UTC date) invalidates the cached apt layer, so security
# updates are picked up at least daily even when the layer comes from a remote cache.
ARG APT_REFRESH=""
RUN : "apt refresh ${APT_REFRESH}" \
 && apt-get update \
 && apt-get upgrade -y --no-install-recommends \
 && apt-get install -y --no-install-recommends \
      chromium \
      tesseract-ocr tesseract-ocr-spa \
      fonts-dejavu-core fonts-liberation fonts-noto-color-emoji \
      tzdata ca-certificates \
 && groupadd --system --gid 10001 dwt \
 && useradd --system --uid 10001 --gid dwt --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin dwt \
 && install -d -o dwt -g dwt -m 0700 /var/lib/dailyworktime \
 && apt-get clean \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/log/apt /var/log/dpkg.log /usr/share/doc /usr/share/man \
 && rm -f /usr/bin/apt /usr/bin/apt-* /usr/bin/dpkg /usr/bin/dpkg-* \
          /usr/bin/perl /usr/bin/perl5* \
          /usr/bin/bash /usr/bin/rbash /usr/bin/dash /usr/bin/sh

COPY --from=build /out/dailyworktime /usr/local/bin/dailyworktime

# CHROMIUM_PATH is the real binary (/usr/bin/chromium is a shell wrapper).
# CHROMIUM_NO_SANDBOX: Docker's default seccomp profile blocks the user
# namespaces Chromium's sandbox needs; see "Imagen Docker" in the README.
# HOME and XDG_* point to /tmp: the user has no home and the root file system
# may be mounted read-only (mount a tmpfs on /tmp then).
ENV HTTP_ADDR=0.0.0.0:8080 \
    STORAGE_DIR=/var/lib/dailyworktime \
    TEXT_READER=ocr \
    TESSERACT_PATH=/usr/bin/tesseract \
    CHROMIUM_PATH=/usr/lib/chromium/chromium \
    CHROMIUM_NO_SANDBOX=true \
    HOME=/tmp \
    XDG_CONFIG_HOME=/tmp/.config \
    XDG_CACHE_HOME=/tmp/.cache \
    TZ=UTC

# The working directory is root-owned, so nobody can drop a .env where the
# binary looks for one: configuration comes from the environment.
WORKDIR /
VOLUME ["/var/lib/dailyworktime"]
USER 10001:10001
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["/usr/local/bin/dailyworktime", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/dailyworktime"]
CMD ["serve"]
