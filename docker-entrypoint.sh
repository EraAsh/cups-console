#!/bin/sh
set -eu

mkdir -p /data/uploads /var/run/cups /var/log/cups
chown -R cupsconsole:cupsconsole /data
chmod 700 /data /data/uploads

# CUPS must keep its daemon privileges; the console itself runs unprivileged.
child_pids=""
shutdown() {
    trap - TERM INT EXIT
    if [ -n "${child_pids}" ]; then
        kill -TERM ${child_pids} 2>/dev/null || true
        wait ${child_pids} 2>/dev/null || true
    fi
    exit 0
}
trap shutdown TERM INT EXIT

# Keep cupsd in the foreground so PID 1 can supervise it.
cupsd -f &
cups_pid=$!
child_pids="$cups_pid"

for attempt in $(seq 1 20); do
    if lpstat -r >/dev/null 2>&1; then
        break
    fi
    sleep 0.25
done

if ! kill -0 "$cups_pid" 2>/dev/null || ! lpstat -r >/dev/null 2>&1; then
    echo "cupsd exited before readiness" >&2
    exit 1
fi

runuser -u cupsconsole -- /usr/local/bin/cups-console &
console_pid=$!
child_pids="$cups_pid $console_pid"
while kill -0 "$cups_pid" 2>/dev/null && kill -0 "$console_pid" 2>/dev/null; do
    sleep 1
done
status=0
if ! kill -0 "$cups_pid" 2>/dev/null; then
    status=1
fi
kill -TERM "$cups_pid" "$console_pid" 2>/dev/null || true
wait "$cups_pid" "$console_pid" 2>/dev/null || true
exit "$status"
