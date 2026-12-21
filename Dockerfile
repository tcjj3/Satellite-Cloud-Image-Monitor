FROM golang:1.23-bookworm AS builder

WORKDIR /build
COPY go.mod ./
COPY *.go ./

ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/main .

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /out/main /app/main

VOLUME ["/app/archived"]

ENTRYPOINT ["/app/main"]
