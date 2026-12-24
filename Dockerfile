FROM --platform=$BUILDPLATFORM oven/bun:1.4.2-slim@sha256:cb3bbbb08e13a4a2ff400f24c7a2a1d5efa83f6ef8544d52d95a519631e2fc61 AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock web/bunfig.toml ./
RUN --mount=type=cache,target=/bun-cache,sharing=locked BUN_INSTALL_CACHE_DIR=/bun-cache bun install --frozen-lockfile
COPY web/ ./
COPY spec/route/ /src/spec/route/
RUN bun run build

FROM --platform=$BUILDPLATFORM oven/bun:1.4.2-slim@sha256:cb3bbbb08e13a4a2ff400f24c7a2a1d5efa83f6ef8544d52d95a519631e2fc61 AS harness
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src/harness
COPY harness/package.json harness/bun.lock harness/bunfig.toml ./
RUN --mount=type=cache,target=/bun-cache,sharing=locked BUN_INSTALL_CACHE_DIR=/bun-cache bun install --frozen-lockfile
COPY harness/ ./
COPY internal/egress/addresses.json /src/internal/egress/
COPY internal/agent/prompts/*.md /src/internal/agent/prompts/
COPY internal/agent/prompts/playbook/ /src/internal/agent/prompts/playbook/
COPY spec/examples/checkout-service-health.json /src/spec/examples/
COPY spec/route/ /src/spec/route/
RUN case "$TARGETARCH" in amd64) bun_arch=x64 ;; arm64) bun_arch=arm64 ;; *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; esac && \
    bun build --compile --minify --target="bun-linux-${bun_arch}" --define "HARNESS_VERSION=\"${VERSION}\"" src/main.ts --outfile /out/observebase-harness

FROM --platform=$BUILDPLATFORM oven/bun:1.4.2-slim@sha256:cb3bbbb08e13a4a2ff400f24c7a2a1d5efa83f6ef8544d52d95a519631e2fc61 AS packages
WORKDIR /src
COPY web/package.json web/bun.lock web/bunfig.toml web/
COPY harness/package.json harness/bun.lock harness/bunfig.toml harness/
RUN --mount=type=cache,target=/bun-cache,sharing=locked export BUN_INSTALL_CACHE_DIR=/bun-cache && \
    (cd web && bun install --frozen-lockfile) && (cd harness && bun install --frozen-lockfile)

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS licenses
WORKDIR /src
COPY . .
COPY --from=packages /src/web/node_modules web/node_modules
COPY --from=packages /src/harness/node_modules harness/node_modules
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go run ./tools/thirdparty -out /out

FROM web AS enterprise-web
COPY ee/web/ /src/ee/web/
WORKDIR /src/ee/web
RUN ln -s ../../web/node_modules node_modules && bun run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS source
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ENV CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/web/dist ./internal/server/webdist
COPY --from=web /src/web/dist-panel/panel.html ./internal/server/mcp/panelapp/panel.html

FROM source AS server
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -tags nomsgpack -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/observebase-server ./cmd/observebase-server && mkdir /out/data

FROM source AS enterprise-server
COPY --from=enterprise-web /src/ee/edition/webdist ./ee/edition/webdist
WORKDIR /src/ee
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -tags nomsgpack -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/observebase-server ./cmd/observebase-ee && mkdir /out/data

FROM gcr.io/distroless/base-nossl-debian13:nonroot@sha256:a6d287ece9070d33e24682f426e24c95f3ee30ca5a5ffc0826d6be87aba0441b AS runtime
COPY --from=harness /out/observebase-harness /usr/local/bin/observebase-harness
COPY LICENSE NOTICE /usr/share/doc/observebase/
COPY --from=licenses /out/THIRD_PARTY_LICENSES.txt /out/javascript-packages.spdx.json /usr/share/doc/observebase/
ENV OBSERVEBASE_HTTP_ADDR=:8080 OBSERVEBASE_DATA_DIR=/var/lib/observebase
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=12 \
    CMD ["/usr/local/bin/observebase-server", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/observebase-server"]

FROM runtime AS enterprise
COPY ee/LICENSE /usr/share/doc/observebase/ee/LICENSE
COPY --from=enterprise-server /out/observebase-server /usr/local/bin/observebase-server
COPY --from=enterprise-server --chown=65532:65532 --chmod=700 /out/data /var/lib/observebase

FROM runtime AS open
COPY --from=server /out/observebase-server /usr/local/bin/observebase-server
COPY --from=server --chown=65532:65532 --chmod=700 /out/data /var/lib/observebase
