#!/bin/sh
set -eu

mkdir -p /data/uploads /var/run/cups /var/log/cups
chown -R cupsconsole:cupsconsole /data
chmod 700 /data /data/uploads

# CUPS must keep its daemon privileges; the console itself runs unprivileged.
cupsd

for attempt in $(seq 1 20); do
    if lpstat -r >/dev/null 2>&1; then
        break
    fi
    sleep 0.25
done

exec runuser -u cupsconsole -- /usr/local/bin/cups-console
