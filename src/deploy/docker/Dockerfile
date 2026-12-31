FROM node:26.13.0-bookworm-slim AS web

WORKDIR /frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/tsconfig.json frontend/vite.config.ts frontend/web.html ./
COPY frontend/src/ ./src/
RUN npm run build:web

FROM golang:1.27.4-bookworm AS build

ARG TARGETARCH
WORKDIR /src
RUN apt-get update && apt-get install -y --no-install-recommends jq bzip2 unzip \
    && rm -rf /var/lib/apt/lists/*

COPY scripts/syncthing.lock.json ./syncthing.lock.json
RUN set -eu; \
    test "$TARGETARCH" = amd64; \
    key=x86_64-unknown-linux-gnu; \
    version="$(jq -er '.version' syncthing.lock.json)"; \
    archive="$(jq -er --arg key "$key" '.assets[$key].archive' syncthing.lock.json)"; \
    digest="$(jq -er --arg key "$key" '.assets[$key].sha256' syncthing.lock.json)"; \
    url="https://github.com/syncthing/syncthing/releases/download/$version/$archive"; \
    test "$archive" = "syncthing-linux-amd64-$version.tar.gz"; \
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 20 --output /tmp/engine.tar.gz "$url"; \
    printf '%s  /tmp/engine.tar.gz\n' "$digest" | sha256sum -c -; \
    mkdir -p /tmp/engine /out/notices; \
    tar -xzf /tmp/engine.tar.gz --strip-components=1 -C /tmp/engine; \
    install -m 0755 /tmp/engine/syncthing /out/syncthing; \
    cp /tmp/engine/LICENSE.txt /tmp/engine/AUTHORS.txt /tmp/engine/README.txt /out/notices/; \
    printf 'Official unmodified Syncthing %s (MPL-2.0)\nCorresponding source: https://github.com/syncthing/syncthing/tree/%s\nOfficial release: %s\nArchive SHA-256: %s\n' "$version" "$version" "$url" "$digest" > /out/notices/SOURCE.txt; \
    rm -rf /tmp/engine /tmp/engine.tar.gz

# Preserve the exact upstream notices even when raw.githubusercontent.com
# is unavailable. Restic source: https://github.com/restic/restic/blob/v0.19.1/LICENSE
COPY scripts/licenses/*.txt ./licenses/
RUN set -eu; \
    version=0.19.1; \
    archive="restic_${version}_linux_amd64.bz2"; \
    digest=f415415624dcc452f2a02b8c33641791a8c6d6d3b65bbb3543fcf9a25151585c; \
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 20 \
      --output /tmp/restic.bz2 "https://github.com/restic/restic/releases/download/v$version/$archive"; \
    printf '%s  %s\n' "$digest" /tmp/restic.bz2 | sha256sum -c -; \
    bzip2 -dc /tmp/restic.bz2 > /out/restic; \
    chmod 0755 /out/restic; \
    cp "licenses/restic-v$version.txt" /out/restic-license.txt; \
    printf '%s  /out/restic-license.txt\n' 6f08a01a9fab5b24e139a09f15cc24a73087c7bc09e3bacf099fdf2d767bf897 | sha256sum -c -; \
    rm /tmp/restic.bz2

# Keep WebDAV backup transport aligned with the tested redirect behavior.
COPY scripts/rclone.lock.json ./rclone.lock.json
RUN set -eu; \
    key=x86_64-unknown-linux-gnu; \
    version="$(jq -er '.version' rclone.lock.json)"; \
    archive="$(jq -er --arg key "$key" '.assets[$key].archive' rclone.lock.json)"; \
    digest="$(jq -er --arg key "$key" '.assets[$key].sha256' rclone.lock.json)"; \
    program="$(jq -er --arg key "$key" '.assets[$key].executableSha256' rclone.lock.json)"; \
    test "$archive" = "rclone-$version-linux-amd64.zip"; \
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 20 \
      --output /tmp/rclone.zip "https://github.com/rclone/rclone/releases/download/$version/$archive" || \
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 20 \
      --output /tmp/rclone.zip "https://downloads.rclone.org/$version/$archive"; \
    printf '%s  /tmp/rclone.zip\n' "$digest" | sha256sum -c -; \
    unzip -p /tmp/rclone.zip "rclone-$version-linux-amd64/rclone" > /out/rclone; \
    printf '%s  /out/rclone\n' "$program" | sha256sum -c -; \
    chmod 0755 /out/rclone; \
    cp "licenses/rclone-$version.txt" /out/rclone-license.txt; \
    printf '%s  /out/rclone-license.txt\n' "$(jq -er '.licenseSha256' rclone.lock.json)" | sha256sum -c -; \
    rm /tmp/rclone.zip

# Optional, managed connector. The only runtime ingress is the independent
# sharing listener on loopback. No cloudflared configuration in the host.
COPY scripts/cloudflared.lock.json ./cloudflared.lock.json
RUN set -eu; \
    version="$(jq -er '.version' cloudflared.lock.json)"; \
    program="$(jq -er '."linux-amd64".file' cloudflared.lock.json)"; \
    test "$program" = cloudflared-linux-amd64; \
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 20 \
      --output /out/cloudflared "https://github.com/cloudflare/cloudflared/releases/download/$version/$program"; \
    printf '%s  /out/cloudflared\n' "$(jq -er '."linux-amd64".sha256' cloudflared.lock.json)" | sha256sum -c -; \
    chmod 0755 /out/cloudflared; \
    cp "licenses/cloudflared-$version.txt" /out/cloudflared-license.txt; \
    printf '%s  /out/cloudflared-license.txt\n' "$(jq -er '.licenseSha256' cloudflared.lock.json)" | sha256sum -c -

COPY VERSION ./VERSION
COPY agent/go.mod agent/go.sum ./agent/
COPY agent/cmd/synccat-server ./agent/cmd/synccat-server
COPY agent/internal/network ./agent/internal/network
COPY agent/internal/observe ./agent/internal/observe
COPY agent/internal/connectivity ./agent/internal/connectivity
COPY agent/internal/tailnet ./agent/internal/tailnet
COPY agent/internal/shareinvite ./agent/internal/shareinvite
COPY agent/internal/sharing ./agent/internal/sharing
COPY agent/internal/tunnel ./agent/internal/tunnel
COPY agent/internal/syncthing ./agent/internal/syncthing
COPY agent/internal/webadmin ./agent/internal/webadmin
COPY agent/internal/updatefeed ./agent/internal/updatefeed
COPY scripts/desktop-update-public-key.txt ./desktop-update-public-key.txt
WORKDIR /src/agent
RUN set -eu; \
    SYNCCAT_TEST_RESTIC=/out/restic SYNCCAT_TEST_RCLONE=/out/rclone CGO_ENABLED=0 GOTOOLCHAIN=local \
      go test -mod=readonly -count=1 -v -run '^Test(Backup|Background)' ./internal/webadmin ./cmd/synccat-server \
      > /tmp/background-tests.log || { cat /tmp/background-tests.log; exit 1; }; \
    cat /tmp/background-tests.log; \
    grep -q '^--- PASS: TestBackupWebDAVRedirectIsolation ' /tmp/background-tests.log; \
    grep -q '^--- PASS: TestBackupWebDAVRestore ' /tmp/background-tests.log; \
    grep -q '^--- PASS: TestBackupLocalRetentionAndRestore ' /tmp/background-tests.log; \
    grep -q '^--- PASS: TestBackgroundIndependentOfWebListener ' /tmp/background-tests.log
RUN set -eu; \
    release="$(tr -d '\r\n' < ../VERSION)"; \
    engine="$(jq -er '.version' ../syncthing.lock.json)"; \
    update_key="$(tr -d '\r\n' < ../desktop-update-public-key.txt)"; \
    CGO_ENABLED=0 GOTOOLCHAIN=local go build -mod=readonly -trimpath -buildvcs=false \
      -ldflags "-s -w -X main.appVersion=$release -X main.engineVersion=$engine -X main.updatePublicKey=$update_key" \
      -o /out/synccat-server ./cmd/synccat-server

FROM debian:bookworm-slim

RUN install -d -m 0700 -o 10001 -g 10001 /var/lib/synccat /spaces /backups /run/synccat-backup-secrets
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/syncthing /out/synccat-server /out/restic /out/rclone /out/cloudflared /usr/local/bin/
COPY --from=build /out/cloudflared-license.txt /usr/share/licenses/cloudflared/LICENSE
COPY --from=build /out/notices/ /usr/share/licenses/syncthing/
COPY --from=build /out/rclone-license.txt /usr/share/licenses/rclone/LICENSE
COPY --from=build /out/restic-license.txt /usr/share/licenses/restic/LICENSE
COPY --from=web /frontend/dist-web/ /usr/share/synccat/web/
ENV HOME=/var/lib/synccat
USER 10001:10001

EXPOSE 22001/tcp 22001/udp 17680/tcp
ENTRYPOINT ["synccat-server"]
CMD ["serve", "--web-listen", ":17680"]
