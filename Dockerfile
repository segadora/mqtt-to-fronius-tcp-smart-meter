# syntax=docker/dockerfile:1

# Build stage
FROM golang:1.27.5-alpine AS build
WORKDIR /src

# Dependencies first, so a source-only change doesn't re-download modules.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /mqtt-to-fronius-tcp-smart-meter .

# Runtime stage
FROM alpine:3.25
RUN apk add --no-cache ca-certificates
COPY --from=build /mqtt-to-fronius-tcp-smart-meter /usr/local/bin/mqtt-to-fronius-tcp-smart-meter
EXPOSE 502
ENTRYPOINT ["/usr/local/bin/mqtt-to-fronius-tcp-smart-meter", "-config", "/etc/mqtt-to-fronius-tcp-smart-meter/config.yaml"]
