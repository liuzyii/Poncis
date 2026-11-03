# syntax=docker/dockerfile:1.7
ARG GO_IMAGE=golang:1.26.10-bookworm
ARG ALPINE_IMAGE=alpine:3.23
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
# Keep downloaded modules in this layer: GHA layer exports omit cache-mount data.
RUN --mount=type=secret,id=proxy_ca \
    if [ -f /run/secrets/proxy_ca ]; then export SSL_CERT_FILE=/run/secrets/proxy_ca; fi; \
    go mod download
COPY . .
ARG APP_VERSION
ARG PONCIS_REVISION
RUN --mount=type=cache,target=/root/.cache/go-build \
    printf '%s' "$APP_VERSION" | grep -Eq '^[0-9]+\.[0-9]+(\.[0-9]+)?$' \
    && printf '%s' "$PONCIS_REVISION" | grep -Eq '^[0-9a-f]{40}$' \
    && CGO_ENABLED=0 go build -tags=nomsgpack -trimpath \
       -ldflags="-s -w -X main.version=$APP_VERSION -X main.revision=$PONCIS_REVISION" -o /out/poncis ./cmd

FROM ${ALPINE_IMAGE}
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chmod=0555 /out/poncis /poncis
COPY --from=build /src/configs/automation /configs/automation
ENV AUTOMATION_CONFIG_DIR=/configs/automation
RUN mkdir /data && chown 65532:65532 /data && chmod 0750 /data
USER 65532:65532
ENTRYPOINT ["/poncis"]
CMD ["server", "--listen=:8080"]
EXPOSE 8080
