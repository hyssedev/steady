# build: a static binary (pure go sqlite), cross-compiled from the host's platform for the target one
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/steady ./cmd/steady \
    && mkdir /out/data

# run: only the binary and ca certs, as a non-root uid, with config.yaml and steady.db in the /data volume
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/steady /usr/local/bin/steady
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
WORKDIR /data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/steady"]
