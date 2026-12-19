# syntax=docker/dockerfile:1
# One image, both modes: `zerostack control` and `zerostack origin`.

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./internal/webui/dist
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags webui,nodynamic \
      -ldflags "-s -w \
        -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Version=${VERSION} \
        -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Commit=${COMMIT} \
        -X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Date=${DATE}" \
      -o /out/zerostack ./cmd/zerostack
# Data directories owned by the runtime user, so fresh named volumes are writable.
RUN mkdir -p /out/data/control /out/data/content/sites /out/data/releases

FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.version=$VERSION
COPY --from=build /out/zerostack /usr/local/bin/zerostack
COPY LICENSE THIRD_PARTY_NOTICES /licenses/
COPY --from=build --chown=65532:65532 /out/data /var/lib/zerostack
USER 65532:65532
ENV ZEROSTACK_DATA_DIR=/var/lib/zerostack \
    ZEROSTACK_CONTROL_ADDR=0.0.0.0:8080 \
    ZEROSTACK_ORIGIN_ADDR=0.0.0.0:8081 \
    ZEROSTACK_FORMS_ADDR=0.0.0.0:8082
EXPOSE 8080 8081 8082
ENTRYPOINT ["/usr/local/bin/zerostack"]
CMD ["control"]
