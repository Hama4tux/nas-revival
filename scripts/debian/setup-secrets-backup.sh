#!/bin/bash
# Owner's workstation: let the NAS pull an encrypted archive of ~/.secrets read-only (backup-pull task "ubuntusecrets").
# Run on the workstation (not the NAS). Idempotent.
#   NAS=<ssh alias of the NAS> NAS_IP=<NAS IPv4> scripts/debian/setup-secrets-backup.sh
# Layout: the real data live in ~/.nas-export/secrets, ~/.secrets is a symlink to it.
# The NAS sees only ~/.nas-export-enc (rrsync root) with secrets/secrets.tar.age, made daily at 05:10 by
# encrypt-secrets-backup.sh (user crontab). The private key stays in ~/.secrets/nas-secrets-backup/age.key;
# the owner must also keep a copy away from this computer, otherwise the backup cannot be opened after a loss.
# Then the task on the NAS (as root; helper-call is backend/cmd/helper-call):
#   runuser -u nas-revival -- helper-call backup.test '{"host":"<ws-ip>","port":22,"user":"<user>","path":"secrets"}'
#   helper-call task.get, append {"id":"ubuntusecrets","name":"Záloha secrets (Ubuntu)","type":"backup-pull",
#     "enabled":true,"schedule":{"kind":"daily","time":"05:30"},"backup":{"dest":{"share":"data",
#     "folder":"daily-backup"},"host":"<ws-ip>","port":22,"user":"<user>","paths":["secrets"],"keepDays":35,
#     "bwlimitKiB":0,"excludes":[]}}
#   runuser -u nas-revival -- helper-call -user <admin> task.set '{"tasks":[...]}'
set -euo pipefail
NAS="${NAS:-nsa310}"
NAS_IP="${NAS_IP:?set NAS_IP to the NAS address (authorized_keys from=)}"
EXP="$HOME/.nas-export"          # real data, not visible to the NAS
ENC="$HOME/.nas-export-enc"      # what the NAS may read
KEYS="$HOME/.secrets/nas-secrets-backup"
AGE_VERSION=v1.3.2
here="$(cd "$(dirname "$0")" && pwd)"
command -v rrsync >/dev/null || { echo "rrsync missing (package rsync)" >&2; exit 1; }
install -d -m 700 "$EXP"
if [ -d "$HOME/.secrets" ] && [ ! -L "$HOME/.secrets" ]; then
  [ -e "$EXP/secrets" ] && { echo "$EXP/secrets exists, refusing to move ~/.secrets" >&2; exit 1; }
  mv "$HOME/.secrets" "$EXP/secrets"
  ln -s "$EXP/secrets" "$HOME/.secrets"
fi
if [ ! -x "$HOME/.local/bin/age" ] || [ ! -x "$HOME/.local/bin/age-keygen" ]; then
  GOBIN="$HOME/.local/bin" "${GO:-go}" install "filippo.io/age/cmd/age@$AGE_VERSION" "filippo.io/age/cmd/age-keygen@$AGE_VERSION"
fi
install -d -m 700 "$KEYS" "$ENC"
if [ ! -e "$KEYS/recipient.txt" ]; then
  [ -e "$KEYS/age.key" ] || (umask 077; "$HOME/.local/bin/age-keygen" -o "$KEYS/age.key" 2>/dev/null)
  (umask 077; "$HOME/.local/bin/age-keygen" -y "$KEYS/age.key" >"$KEYS/recipient.txt")
fi
"$here/encrypt-secrets-backup.sh"
crontab -l 2>/dev/null | grep -qF encrypt-secrets-backup.sh || {
  { crontab -l 2>/dev/null || true; echo "10 5 * * * $here/encrypt-secrets-backup.sh 2>&1 | logger -t nas-secrets-backup"; } | crontab -
}
key="$(ssh "$NAS" cat /var/lib/nas-backup/.ssh/id_ed25519.pub)"
line="from=\"$NAS_IP\",restrict,command=\"rrsync -ro $ENC\" $key"
touch "$HOME/.ssh/authorized_keys"
chmod 600 "$HOME/.ssh/authorized_keys"
# Switch an older entry that exported the plain files.
sed -i "s|command=\"rrsync -ro $EXP\"|command=\"rrsync -ro $ENC\"|" "$HOME/.ssh/authorized_keys"
grep -qF "$key" "$HOME/.ssh/authorized_keys" || echo "$line" >> "$HOME/.ssh/authorized_keys"
echo "ok: export $ENC (read-only for the NAS backup key from $NAS_IP)"
