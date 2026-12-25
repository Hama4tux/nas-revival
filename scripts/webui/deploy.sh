#!/usr/bin/env bash
# Install a web UI build (scripts/webui/build.sh) on the NAS and restart the web service and the helper.
# Usage: scripts/webui/deploy.sh [ssh-host]   (default nsa310; root over SSH)
# Installs the binary and the units of both services (they belong together: the web reads SMART through
# the helper). The previous files stay as *.prev; when the web does not come back within 60 s they are
# put back. Restarting the helper stops a running restore from a backup, so the script refuses then.
set -euo pipefail
repo="$(cd "$(dirname "$0")/../.." && pwd)"
host="${1:-nsa310}"
out="$repo/output/webui"
bin="$out/nas-revival-armv5"
[ -f "$bin" ] || { echo "missing $bin – run scripts/webui/build.sh first" >&2; exit 1; }
(cd "$out" && sha256sum -c --quiet SHA256SUMS)
sum="$(cut -d' ' -f1 "$out/SHA256SUMS")"

scp -q "$bin" "$host:/usr/local/bin/nas-revival.new"
for u in nas-revival nas-revival-helper; do
  scp -q "$repo/deploy/debian/$u.service" "$host:/etc/systemd/system/$u.service.new"
done
ssh "$host" bash -s -- "$sum" <<'EOF'
set -euo pipefail
sum="$1"; bin=/usr/local/bin/nas-revival; units=/etc/systemd/system
files=("$bin" "$units/nas-revival.service" "$units/nas-revival-helper.service")
echo "$sum  $bin.new" | sha256sum -c --quiet
if command -v helper-call >/dev/null; then
  st="$(runuser -u nas-revival -- helper-call backup.restore.status '{}' 2>/dev/null || true)"
  if grep -Eq '"state": *"(scanning|copying)"' <<<"$st"; then
    rm -f "${files[@]/%/.new}"; echo "a restore from a backup is running, try again later" >&2; exit 1
  fi
fi
chmod 0755 "$bin.new"; chmod 0644 "$units"/nas-revival{,-helper}.service.new
restart() { systemctl daemon-reload; systemctl restart nas-revival-helper; systemctl restart nas-revival; }
for f in "${files[@]}"; do cp -p "$f" "$f.prev"; mv -f "$f.new" "$f"; done
restart || true
for _ in $(seq 60); do
  if systemctl is-active --quiet nas-revival && systemctl is-active --quiet nas-revival-helper \
    && [ -S /run/nas-revival-helper/helper.sock ] && curl -ksf -o /dev/null https://127.0.0.1:8443/; then
    echo "nas-revival is up (sha256 ${sum:0:12})"; exit 0
  fi
  sleep 1
done
echo "nas-revival did not come up, restoring the previous version" >&2
journalctl -u nas-revival -u nas-revival-helper -n 30 --no-pager >&2 || true
for f in "${files[@]}"; do cp -p "$f.prev" "$f"; done
restart
exit 1
EOF
