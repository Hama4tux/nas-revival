#!/bin/bash
# Tests for scripts/debian/trial-kernel.sh and uboot-env.pl with files instead of NAND. Run: bash tests/test_trial_kernel.sh
# shellcheck disable=SC2034,SC2317
set -uo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
TRIAL_KERNEL_LIB=1 . "$repo/scripts/debian/trial-kernel.sh"
set +e
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
WORK="$T/work"; ROOT="$T/root"; BACKUP_DIR="$T/bak"; SLOT_A="$T/a"; SLOT_B="$T/b"; ENV_DEV="$T/env"
mkdir -p "$WORK"; fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: got '$2', want '$3'"; fail=1; fi; }
rc() { "$@" >/dev/null 2>&1; echo $?; }

# Fake flash tools; every write is logged, BREAK_ENV=n corrupts the first n environment writes.
nanddump() { head -c "$3" "$6" > "$5"; }                       # -q -l LEN -f OUT DEV
flash_erase() { echo "erase $(basename "$2")" >> "$T/log"; : > "$2"; }
nandwrite() {
  [ "$2" = -p ] && shift
  cp "$3" "$2"; echo "write $(basename "$2")" >> "$T/log"
  if [ "$2" = "$ENV_DEV" ] && [ "${BREAK_ENV:-0}" -gt 0 ]; then BREAK_ENV=$((BREAK_ENV - 1)); printf X | dd of="$2" bs=1 seek=9 conv=notrunc status=none; fi
}
depmod() { :; }

mkimg() { python3 -I - "$1" "$2" <<'PY'
import struct,sys
body=sys.argv[2].encode()*50
open(sys.argv[1],'wb').write(struct.pack('>7I4B32s',0x27051956,0,0,len(body),0,0,0,5,2,2,0,('Linux-'+sys.argv[2]+'-nsa310a').encode())+body)
PY
}
mkenv() { python3 -I - "$1" "$2" "$BOOTDEB" <<'PY'
import sys,zlib
v=['bootdelay=2','ethaddr=00:00:00:00:00:01','slotA=nand read.e 0x2000000 0x4640000 0xA00000; bootm 0x2000000',
   'slotB=nand read.e 0x2000000 0x5040000 0xA00000; bootm 0x2000000','bootdeb='+sys.argv[3],'bootcmd='+sys.argv[2],'xbootcmd=keep']
b=('\0'.join(v)+'\0\0').encode(); b+=b'old rubbish'; b+=bytes(0x1fffc-len(b))
open(sys.argv[1],'wb').write(zlib.crc32(b).to_bytes(4,'little')+b)
PY
}
reset() {
  rm -rf "$ROOT" "$BACKUP_DIR" "$T/new"; mkdir -p "$ROOT/usr/lib/modules" "$T/new" "$T/m/usr/lib/modules/6.12.2-nr1/kernel"
  ln -s usr/lib "$ROOT/lib"; RUNNING=6.12.1-nr1; BREAK_ENV=0
  mkimg "$SLOT_A" 6.12.1-nr1; mkimg "$SLOT_B" 6.12.1; mkimg "$T/new/uImage" 6.12.2-nr1; mkenv "$ENV_DEV" "$NORMAL"
  echo x > "$T/m/usr/lib/modules/6.12.2-nr1/kernel/x.ko"; tar -C "$T/m" -czf "$T/new/m.tgz" usr
  (cd "$T/new" && sha256sum uImage m.tgz > SHA256SUMS)
  cp "$SLOT_A" "$T/a0"; cp "$SLOT_B" "$T/b0"; cp "$ENV_DEV" "$T/env0"; : > "$T/log"
}
same() { cmp -s "$1" "$2" && echo same || echo differs; }

reset
check "env get" "$(env_get "$ENV_DEV" bootcmd)" "$NORMAL"
check "env get missing" "$(rc env_get "$ENV_DEV" nope)" 1
perl "$repo/scripts/debian/uboot-env.pl" set "$ENV_DEV" "$T/e2" bootcmd "$TRIAL"
check "only bootcmd changed, CRC valid (python)" "$(python3 -I - "$ENV_DEV" "$T/e2" <<'PY'
import sys,zlib
def p(f):
    d=open(f,'rb').read(); assert len(d)==0x20000 and int.from_bytes(d[:4],'little')==zlib.crc32(d[4:])
    return d[4:d.index(b'\0\0',4)].split(b'\0')
a,b=map(p,sys.argv[1:]); print([x.split(b'=')[0].decode() for x,y in zip(a,b) if x!=y], len(a)==len(b))
PY
)" "['bootcmd'] True"
printf X | dd of="$T/e2" bs=1 seek=99 conv=notrunc status=none
check "bad CRC refused" "$(rc env_get "$T/e2" bootcmd)" 255
check "trial command restores and saves before booting B" "${TRIAL%%; setenv bootargs*}" "setenv bootcmd run bootdeb; saveenv"

check "--check passes" "$(rc arm 1 "$T/new/uImage" "$T/new/m.tgz")" 0
check "--check writes nothing" "$(cat "$T/log")" ""
check "arm" "$(rc arm 0 "$T/new/uImage" "$T/new/m.tgz")" 0
check "write order: B, then environment" "$(tr '\n' ' ' < "$T/log")" "erase b write b erase env write env "
check "slot A untouched" "$(same "$SLOT_A" "$T/a0")" same
check "slot B = new" "$(same "$SLOT_B" "$T/new/uImage")" same
check "bootcmd armed" "$(env_get "$ENV_DEV" bootcmd)" "$TRIAL"
check "environment backup" "$(same "$BACKUP_DIR"/mtd1-*.bin "$T/env0")" same
check "second arm refused" "$(rc arm 0 "$T/new/uImage" "$T/new/m.tgz")" 1
check "promote refused while armed" "$(rc promote)" 1

mkenv "$ENV_DEV" "$NORMAL"; : > "$T/log"          # what U-Boot leaves after the trial boot
check "promote refused on the old kernel" "$(rc promote)" 1
RUNNING=6.12.2-nr1
check "promote" "$(rc promote)" 0
check "promote order: A, then B" "$(tr '\n' ' ' < "$T/log")" "erase a write a erase b write b "
check "A = new, B = old" "$(same "$SLOT_A" "$T/new/uImage") $(same "$SLOT_B" "$T/a0")" "same same"

reset; check "restore-backup" "$(rc restore_backup; tr '\n' ' ' < "$T/log")" "0
erase b write b "
check "backup = A, A and env untouched" "$(same "$SLOT_B" "$T/a0") $(same "$SLOT_A" "$T/a0") $(same "$ENV_DEV" "$T/env0")" "same same same"
reset; RUNNING=6.12.2-nr1; check "restore-backup refused when A is not running" "$(rc restore_backup; cat "$T/log")" 1

reset; check "rearm refused when B holds another kernel" "$(rc rearm "$T/new/uImage"; cat "$T/log")" 1
cp "$T/new/uImage" "$SLOT_B"; RUNNING=6.12.2-nr1
check "rearm writes only the environment" "$(rc rearm "$T/new/uImage"; tr '\n' ' ' < "$T/log")" "0
erase env write env "
check "rearm: armed, slots untouched" "$(env_get "$ENV_DEV" bootcmd | cut -c1-30) $(same "$SLOT_A" "$T/a0") $(same "$SLOT_B" "$T/new/uImage")" "setenv bootcmd run bootdeb; sa same same"
: > "$T/log"; check "rearm refused while armed" "$(rc rearm "$T/new/uImage"; cat "$T/log")" 1

reset; BREAK_ENV=1
arm 0 "$T/new/uImage" "$T/new/m.tgz" >/dev/null 2>&1; check "bad environment write fails" "$?" 1
check "original environment restored" "$(same "$ENV_DEV" "$T/env0")" same
reset; echo x >> "$T/new/m.tgz"; check "checksum mismatch refused" "$(rc arm 0 "$T/new/uImage" "$T/new/m.tgz"; cat "$T/log")" 1
reset; RUNNING=6.12.1; check "A not running refused" "$(rc arm 0 "$T/new/uImage" "$T/new/m.tgz"; cat "$T/log")" 1
reset; mkenv "$ENV_DEV" "run stockboot"; check "unknown bootcmd refused" "$(rc arm 0 "$T/new/uImage" "$T/new/m.tgz"; cat "$T/log")" 1
exit $fail
