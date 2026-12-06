# Multi-arch image: Go cross-compiles on the build machine, so
# `docker buildx build --platform linux/amd64,linux/arm64,linux/arm/v7`
# needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /rtsptohls .

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /rtsptohls /app/rtsptohls
COPY config.json /app/config.json
EXPOSE 8083
ENTRYPOINT ["/app/rtsptohls"]
CMD ["-config", "/app/config.json"]
