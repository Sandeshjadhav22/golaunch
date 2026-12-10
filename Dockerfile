# One image for both `golaunch server` and `golaunch runner`.
# The build stage runs on the build machine's platform and cross-compiles, so multi-arch builds are fast.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/golaunch ./cmd/golaunch

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/golaunch /usr/local/bin/golaunch
LABEL org.opencontainers.image.source="https://github.com/Sandeshjadhav22/golaunch" \
      org.opencontainers.image.description="Open source CI/CD for small teams" \
      org.opencontainers.image.licenses="Apache-2.0"
# The server keeps its database and keys here; mount a volume to keep them.
ENV GOLAUNCH_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["golaunch"]
CMD ["server"]
