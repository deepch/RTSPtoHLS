FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /rtsptohls .

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /rtsptohls /app/rtsptohls
COPY config.json /app/config.json
EXPOSE 8083
ENTRYPOINT ["/app/rtsptohls"]
CMD ["-config", "/app/config.json"]
