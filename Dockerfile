# MeshDisk: one container with Syncthing (transfer) and MeshDisk (agent and web UI, a single
# Go program).
# The Syncthing version can be chosen at build time, e.g.:
#   docker build --build-arg SYNCTHING_VERSION=2.1.7 -t meshdisk .
# Default "2" = latest 2.x at build time (update with --pull).
ARG SYNCTHING_VERSION=2
FROM syncthing/syncthing:${SYNCTHING_VERSION} AS syncthing

# compiled on the builder's platform for the target platform (fast, no emulation)
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
ARG MESHDISK_VERSION=""
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY *.go CHANGELOG*.md ./
# linux/arm/v7 -> GOARM=7 (empty and ignored for amd64/arm64)
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} go build -trimpath \
      -ldflags "-s -w ${MESHDISK_VERSION:+-X github.com/vgottselig/meshdisk/internal/version.Version=$MESHDISK_VERSION}" \
      -o /out/meshdisk ./cmd/meshdisk

FROM alpine:3
COPY --from=syncthing /bin/syncthing /usr/local/bin/syncthing
# Syncthing is passed on unchanged under the MPL 2.0 – its license text goes with it
COPY third_party/syncthing-LICENSE.txt /usr/share/licenses/syncthing/LICENSE
RUN apk add --no-cache tzdata ca-certificates \
 && addgroup -g 1000 meshdisk && adduser -D -u 1000 -G meshdisk meshdisk \
 && mkdir -p /config /data/hold /data/hold2 /data/hold3 /sources \
 && chown -R 1000:1000 /config /data
COPY --from=build /out/meshdisk /usr/local/bin/meshdisk
ENV MESHDISK_CONFIG=/config \
    MESHDISK_HOLD_DIR=/data/hold
USER 1000:1000
# Folders to back up are mounted under /sources – high up (home, whole disk), writable so that
# restores can go back there (into a new folder restored-…).
# Storage locations for copies of others: /data/hold, more e.g. /data/hold2 (another disk).
# 22080 = MeshDisk web UI (MESHDISK_GUI_PORT), 22000 = Syncthing sync, 21027 = local discovery,
# 8384 = Syncthing UI (only with MESHDISK_ST_GUI_PASSWORD, for troubleshooting only)
EXPOSE 22080 22000/tcp 22000/udp 21027/udp
VOLUME ["/config", "/data/hold"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s CMD ["meshdisk", "health"]
ENTRYPOINT ["meshdisk"]
CMD ["run"]
