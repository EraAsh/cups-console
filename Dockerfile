# syntax=docker/dockerfile:1
FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
RUN go build -trimpath -ldflags='-s -w' -o /out/cups-console ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups cups-client curl \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/cups-console /usr/local/bin/cups-console
WORKDIR /app
RUN mkdir -p /data/uploads && chmod 700 /data /data/uploads
EXPOSE 18767
ENV CUPS_CONSOLE_ADDR=0.0.0.0:18767 CUPS_CONSOLE_DATA_DIR=/data
ENTRYPOINT ["/usr/local/bin/cups-console"]
