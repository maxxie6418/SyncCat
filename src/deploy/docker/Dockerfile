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
RUN apt-get update && apt-get install -y --no-install-recommends jq \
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

COPY VERSION ./VERSION
COPY agent/go.mod agent/go.sum ./agent/
COPY agent/cmd/synccat-server ./agent/cmd/synccat-server
COPY agent/internal/observe ./agent/internal/observe
COPY agent/internal/syncthing ./agent/internal/syncthing
COPY agent/internal/webadmin ./agent/internal/webadmin
WORKDIR /src/agent
RUN set -eu; \
    release="$(tr -d '\r\n' < ../VERSION)"; \
    engine="$(jq -er '.version' ../syncthing.lock.json)"; \
    CGO_ENABLED=0 GOTOOLCHAIN=local go build -mod=readonly -trimpath -buildvcs=false \
      -ldflags "-s -w -X main.appVersion=$release -X main.engineVersion=$engine" \
      -o /out/synccat-server ./cmd/synccat-server

FROM debian:bookworm-slim

RUN install -d -m 0700 -o 10001 -g 10001 /var/lib/synccat /spaces
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/syncthing /out/synccat-server /usr/local/bin/
COPY --from=build /out/notices/ /usr/share/licenses/syncthing/
COPY --from=web /frontend/dist-web/ /usr/share/synccat/web/
ENV HOME=/var/lib/synccat
USER 10001:10001

EXPOSE 22001/tcp 22001/udp 17680/tcp
ENTRYPOINT ["synccat-server"]
CMD ["serve", "--web-listen", ":17680"]
