# ---- build ----
FROM golang:1.26-bookworm AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /torrent-stream ./cmd/server

# ---- runtime ----
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends ffmpeg ca-certificates && \
    rm -rf /var/lib/apt/lists/*

COPY --from=builder /torrent-stream /usr/local/bin/torrent-stream

VOLUME ["/data"]
EXPOSE 8080

ENV ADDR=:8080 \
    DATA_DIR=/data

ENTRYPOINT ["torrent-stream"]
