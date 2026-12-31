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
# Keep conversion filters, CJK fonts, SANE and OCR, but no GUI, pip or build tools.
RUN set -eu; \
    printf '%s\n' 'path-exclude=/usr/share/doc/*' 'path-include=/usr/share/doc/*/copyright' 'path-exclude=/usr/share/man/*' 'path-exclude=/usr/share/locale/*' 'path-include=/usr/share/locale/zh*/*' 'path-include=/usr/share/locale/en*/*' > /etc/dpkg/dpkg.cfg.d/01_console; \
    apt-get -o Acquire::Retries=2 update; \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      ca-certificates curl util-linux cups cups-daemon cups-client cups-filters cups-ppdc printer-driver-brlaser poppler-utils ghostscript \
      python3-pil python3-numpy python3-uno python3-olefile fonts-wqy-zenhei fonts-liberation2 \
      sane-utils sane-airscan libusb-0.1-4 tesseract-ocr tesseract-ocr-chi-sim tesseract-ocr-eng \
      libreoffice-writer-nogui libreoffice-calc-nogui libreoffice-impress-nogui; \
    test -x /usr/lib/cups/backend-available/usb; \
    ln -sf ../backend-available/usb /usr/lib/cups/backend/usb; \
    test -x /usr/lib/cups/backend/usb; \
    curl -fsSL --retry 3 -o /tmp/cv.whl https://files.pythonhosted.org/packages/dd/5c/c139a7876099916879609372bfa513b7f1257f7f1a908b0bdc1c2328241b/opencv_python_headless-4.11.0.86-cp37-abi3-manylinux_2_17_x86_64.manylinux2014_x86_64.whl; \
    echo '0e0a27c19dd1f40ddff94976cfe43066fbbe9dfbb2ec1907d66c19caef42a57b  /tmp/cv.whl' | sha256sum -c -; \
    python3 -m zipfile -e /tmp/cv.whl /usr/local/lib/python3.11/dist-packages; \
    python3 -c 'import cv2,uno;print(cv2.__version__)'; \
    rm -rf /usr/lib/udev/hwdb.bin /usr/lib/udev/hwdb.d /usr/local/lib/python3.11/dist-packages/cv2/data/*.xml \
      /usr/lib/libreoffice/share/gallery /usr/lib/libreoffice/share/template /usr/lib/libreoffice/share/wizards \
      /usr/lib/libreoffice/share/basic /usr/share/libreoffice/share/config/images*.zip; \
    rm -rf /tmp/cv.whl /var/lib/apt/lists/* /var/cache/apt/archives/* /usr/share/info/*; \
    find /usr -type d -name __pycache__ -prune -exec rm -rf {} +; \
    groupadd --system cupsconsole; useradd --system --gid cupsconsole --home-dir /app --create-home cupsconsole; \
    usermod -a -G lp cupsconsole; mkdir -p /data/uploads; chown -R cupsconsole:cupsconsole /data /app; chmod 700 /data /data/uploads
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
