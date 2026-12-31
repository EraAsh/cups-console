# syntax=docker/dockerfile:1
FROM node:22-bookworm-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --include=dev --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY --from=web /cmd/server/static/ui ./cmd/server/static/ui
RUN go build -trimpath -ldflags='-s -w' -o /out/cups-console ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups cups-client curl ca-certificates util-linux printer-driver-brlaser poppler-utils ghostscript python3 python3-pil python3-numpy python3-opencv fonts-wqy-zenhei sane-utils sane-airscan libusb-0.1-4 tesseract-ocr tesseract-ocr-chi-sim tesseract-ocr-eng \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system cupsconsole \
    && useradd --system --gid cupsconsole --home-dir /app --create-home cupsconsole \
    && usermod -a -G lp cupsconsole \
    && mkdir -p /data/uploads /app \
    && chown -R cupsconsole:cupsconsole /data /app \
    && chmod 700 /data /data/uploads
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources && apt-get -o Acquire::Retries=2 update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends libreoffice-writer-nogui libreoffice-calc-nogui libreoffice-impress-nogui python3-uno python3-olefile fonts-liberation2 && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
COPY --from=build --chown=cupsconsole:cupsconsole /out/cups-console /usr/local/bin/cups-console
COPY --chown=root:root docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY --chown=root:root watermark.py /usr/local/lib/cups-console/watermark.py
COPY --chown=root:root idcard_kit.py /usr/local/lib/cups-console/idcard_kit.py
COPY --chown=root:root scan_kit.py /usr/local/lib/cups-console/scan_kit.py
# Brother MFC-7360 扫描：安装官方 brscan4 SANE 后端（USB 扫描）
RUN curl -fsSL --retry 2 -o /tmp/brscan4.deb https://download.brother.com/welcome/dlf105200/brscan4-0.4.11-1.amd64.deb \
    && dpkg -i /tmp/brscan4.deb || (apt-get update && apt-get install -y -f && rm -rf /var/lib/apt/lists/*) \
    && rm -f /tmp/brscan4.deb \
    && grep -q brother4 /etc/sane.d/dll.conf
RUN chmod 755 /usr/local/bin/docker-entrypoint.sh /usr/local/lib/cups-console/watermark.py /usr/local/lib/cups-console/idcard_kit.py /usr/local/lib/cups-console/scan_kit.py
WORKDIR /app
EXPOSE 18767
ENV CUPS_CONSOLE_ADDR=0.0.0.0:18767 CUPS_CONSOLE_DATA_DIR=/data
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
