#!/bin/bash
# Owner's workstation: encrypt ~/.secrets into one archive that the NAS may pull.
# Run on the workstation (not the NAS); cron runs it daily before the 05:30 backup task
# (scripts/debian/setup-secrets-backup.sh installs it). Idempotent, needs no password.
# The archive is encrypted to a public key (age). The NAS sees only the export folder, never the plain
# files or the private key. An unchanged ~/.secrets keeps the old archive, so the NAS stores no new version.
# Restore: age -d -i <private key file> secrets.tar.age | tar -x -C <empty folder>
set -euo pipefail
umask 077
SRC="${SECRETS_SRC:-$HOME/.nas-export/secrets}"            # the real folder, ~/.secrets is a symlink to it
OUT="${SECRETS_OUT:-$HOME/.nas-export-enc/secrets}"        # exported to the NAS
KEYS="${SECRETS_KEYS:-$HOME/.secrets/nas-secrets-backup}"  # age.key (private), recipient.txt (public)
STATE="${SECRETS_STATE:-$HOME/.local/state/nas-secrets-backup}"
AGE="${AGE:-$HOME/.local/bin/age}"
[ -d "$SRC" ] || { echo "missing $SRC" >&2; exit 1; }
[ -s "$KEYS/recipient.txt" ] || { echo "missing $KEYS/recipient.txt, run setup-secrets-backup.sh" >&2; exit 1; }
install -d -m 700 "$OUT" "$STATE"
exec 9>"$STATE/lock"; flock -n 9 || { echo "already running" >&2; exit 1; }
pack() { tar -C "$SRC" --sort=name --numeric-owner --format=posix --pax-option=delete=atime,delete=ctime -cf - .; }
sum="$( { cat "$KEYS/recipient.txt"; pack; } | sha256sum | cut -d' ' -f1)"
if [ -s "$OUT/secrets.tar.age" ] && [ "$(cat "$STATE/last" 2>/dev/null)" = "$sum" ]; then
  echo "unchanged"; exit 0
fi
tmp="$(mktemp "$STATE/new.XXXXXX")"; trap 'rm -f -- "$tmp"' EXIT
pack | "$AGE" -R "$KEYS/recipient.txt" -o "$tmp"
# Never publish an archive that cannot be opened. The private key may be moved off this computer later.
if [ -r "$KEYS/age.key" ]; then
  got="$( { cat "$KEYS/recipient.txt"; "$AGE" -d -i "$KEYS/age.key" "$tmp"; } | sha256sum | cut -d' ' -f1)"
  [ "$got" = "$sum" ] || { echo "verification failed, keeping the old archive" >&2; exit 1; }
fi
mv -f "$tmp" "$OUT/secrets.tar.age"
echo "$sum" >"$STATE/last"
echo "encrypted: $OUT/secrets.tar.age"
