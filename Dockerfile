# syntax=docker/dockerfile:1
FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
RUN go build -trimpath -ldflags='-s -w' -o /out/cups-console ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends cups cups-client curl util-linux printer-driver-brlaser poppler-utils ghostscript python3 python3-pil python3-numpy python3-opencv fonts-wqy-zenhei sane-utils sane-airscan tesseract-ocr tesseract-ocr-chi-sim tesseract-ocr-eng \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system cupsconsole \
    && useradd --system --gid cupsconsole --home-dir /app --create-home cupsconsole \
    && usermod -a -G lp cupsconsole \
    && mkdir -p /data/uploads /app \
    && chown -R cupsconsole:cupsconsole /data /app \
    && chmod 700 /data /data/uploads
COPY --from=build --chown=cupsconsole:cupsconsole /out/cups-console /usr/local/bin/cups-console
COPY --chown=root:root docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY --chown=root:root watermark.py /usr/local/lib/cups-console/watermark.py
COPY --chown=root:root idcard_kit.py /usr/local/lib/cups-console/idcard_kit.py
COPY --chown=root:root scan_kit.py /usr/local/lib/cups-console/scan_kit.py
RUN chmod 755 /usr/local/bin/docker-entrypoint.sh /usr/local/lib/cups-console/watermark.py /usr/local/lib/cups-console/idcard_kit.py /usr/local/lib/cups-console/scan_kit.py
WORKDIR /app
EXPOSE 18767
ENV CUPS_CONSOLE_ADDR=0.0.0.0:18767 CUPS_CONSOLE_DATA_DIR=/data
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
