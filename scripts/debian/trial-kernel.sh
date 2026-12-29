#!/bin/bash
# One-shot trial boot of a new kernel without a serial console (runs on the NAS as root), docs/debian/boot.md.
# The running kernel in slot A is not touched. `arm` writes the new kernel to slot B and changes bootcmd so that
# U-Boot first restores and saves the normal bootcmd and only then boots slot B, once:
#   panic → reboot after 15 s to slot A;  hang → power off and on, slot A boots.
# `promote` (only while the new kernel runs) writes it to slot A, verifies, then puts the old one to slot B.
# Never reboots. Every command except --check writes NAND and needs the owner's consent.
# Usage: trial-kernel.sh --check|arm <uImage> <modules-<release>.tar.gz>
#        trial-kernel.sh rearm <uImage>   (one more trial of the kernel already in slot B)
#        trial-kernel.sh disarm|promote|restore-backup   (restore-backup: copy A to B after a failed trial)
# Tests: tests/test_trial_kernel.sh (TRIAL_KERNEL_LIB=1 = functions only).
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UPDATE_KERNEL_LIB=1 . "$here/update-kernel.sh"

ENV_DEV=/dev/mtd1; ENV_BYTES=$((128 * 1024))
BACKUP_DIR=/root/uboot-env-backup
NORMAL='run bootdeb'
# shellcheck disable=SC2016  # $(debargs) is expanded by U-Boot
TRIAL='setenv bootcmd run bootdeb; saveenv; setenv bootargs $(debargs) panic=15; run slotB; run bootdeb'
# shellcheck disable=SC2016
BOOTDEB='setenv bootargs $(debargs); run slotA; run slotB; setenv bootargs $(stockargs); run stockboot'

env_get() { perl "$here/uboot-env.pl" get "$1" "$2"; }

put_env() {
  flash_erase -q "$ENV_DEV" 0 1 && nandwrite -q "$ENV_DEV" "$1" \
    && read_slot "$ENV_DEV" "$ENV_BYTES" "$WORK/env.verify" && cmp -s "$1" "$WORK/env.verify"
}
# set_bootcmd VALUE: back up the environment, change bootcmd only, verify; on failure put the original back.
set_bootcmd() {
  local bak
  read_slot "$ENV_DEV" "$ENV_BYTES" "$WORK/env.old"
  perl "$here/uboot-env.pl" set "$WORK/env.old" "$WORK/env.new" bootcmd "$1" || return 1
  [ "$(env_get "$WORK/env.new" bootcmd)" = "$1" ] || return 1
  (umask 077; mkdir -p "$BACKUP_DIR")
  bak="$BACKUP_DIR/mtd1-$(date +%Y%m%d-%H%M%S).bin"
  (umask 077; cp "$WORK/env.old" "$bak"); sync
  cmp -s "$WORK/env.old" "$bak" || { echo "environment backup failed" >&2; return 1; }
  if put_env "$WORK/env.new"; then echo "  environment verified, backup $bak"; return 0; fi
  echo "ENVIRONMENT VERIFY FAILED, restoring the original" >&2
  if put_env "$WORK/env.old"; then echo "original environment restored" >&2
  else echo "RESTORE FAILED – DO NOT REBOOT OR POWER OFF, backup: $bak" >&2; fi
  return 1
}
# check_env: the saved environment must be exactly the chain this script was designed for.
check_env() {
  read_slot "$ENV_DEV" "$ENV_BYTES" "$WORK/env.cur"
  [ "$(env_get "$WORK/env.cur" bootcmd)" = "$1" ] || { echo "unexpected bootcmd" >&2; return 1; }
  [ "$(env_get "$WORK/env.cur" bootdeb)" = "$BOOTDEB" ] || { echo "unexpected bootdeb" >&2; return 1; }
  case "$(env_get "$WORK/env.cur" slotA)" in *' 0x4640000 '*) ;; *) echo "unexpected slotA" >&2; return 1 ;; esac
  case "$(env_get "$WORK/env.cur" slotB)" in *' 0x5040000 '*) ;; *) echo "unexpected slotB" >&2; return 1 ;; esac
}
# load_slot DEV OUT: read the whole uImage of a slot.
load_slot() {
  local len
  read_slot "$1" 64 "$2.hdr"; len="$(uimage_len "$2.hdr")" || return 1
  [ "$len" -le "$SLOT_BYTES" ] || return 1
  read_slot "$1" "$len" "$2"
}
# is_release FILE RELEASE: the uImage is exactly this release (build-kernel.sh names it Linux-<release>-nsa310a),
# so 6.12.119 does not match 6.12.119-nr1.
is_release() { [ "$(uimage_name "$1")" = "Linux-$2-nsa310a" ]; }

arm() { # CHECK IMG MODS
  local len rel
  len="$(uimage_len "$2")" && [ "$len" -le "$SLOT_BYTES" ] && [ "$(stat -c %s "$2")" -eq "$len" ] \
    || { echo "$2: not a uImage of the right size" >&2; return 1; }
  uimage_fits "$2" || return 1
  (cd "$(dirname "$2")" && sha256sum -c --quiet SHA256SUMS) || { echo "SHA256SUMS mismatch" >&2; return 1; }
  rel="$(modules_release "$3" "$WORK/mods.list")" || return 1
  is_release "$2" "$rel" || { echo "uImage does not match modules $rel" >&2; return 1; }
  [ "$rel" != "$RUNNING" ] || { echo "$rel is already running" >&2; return 1; }
  check_env "$NORMAL" || return 1
  load_slot "$SLOT_A" "$WORK/a.img" || { echo "slot A holds no uImage" >&2; return 1; }
  is_release "$WORK/a.img" "$RUNNING" || { echo "slot A is not the running kernel $RUNNING" >&2; return 1; }
  echo "slot A: $(uimage_name "$WORK/a.img") (running, stays)"
  echo "slot B: $( (load_slot "$SLOT_B" "$WORK/b.img" && uimage_name "$WORK/b.img") || echo '(no uImage)') → $(uimage_name "$2")"
  if [ "$1" = 1 ]; then echo "--check: nothing written"; return 0; fi
  install_modules "$3" "$rel" "$ROOT" || return 1
  depmod -b "$ROOT" -a "$rel" || return 1
  write_slot "$SLOT_B" "$2" || return 1
  sync
  set_bootcmd "$TRIAL" || return 1
  echo "armed: the next boot tries $rel once, every later one starts $RUNNING"
}

promote() {
  check_env "$NORMAL" || return 1
  load_slot "$SLOT_A" "$WORK/a.img" && load_slot "$SLOT_B" "$WORK/b.img" || { echo "unreadable slot" >&2; return 1; }
  is_release "$WORK/b.img" "$RUNNING" || { echo "slot B is not the running kernel $RUNNING" >&2; return 1; }
  if cmp -s "$WORK/a.img" "$WORK/b.img"; then echo "slot A already holds $RUNNING"; return 0; fi
  (umask 077; mkdir -p "$BACKUP_DIR"); cp "$WORK/a.img" "$BACKUP_DIR/previous-uImage"; sync
  write_slot "$SLOT_A" "$WORK/b.img" || { echo "slot B still holds the working kernel" >&2; return 1; }
  write_slot "$SLOT_B" "$WORK/a.img" || return 1
  sync; echo "promoted: slot A = $RUNNING, slot B = $(uimage_name "$WORK/a.img")"
}

# restore_backup: slot B = copy of the running kernel in slot A (after a failed trial); environment untouched.
restore_backup() {
  check_env "$NORMAL" || return 1
  load_slot "$SLOT_A" "$WORK/a.img" && is_release "$WORK/a.img" "$RUNNING" \
    || { echo "slot A is not the running kernel $RUNNING" >&2; return 1; }
  write_slot "$SLOT_B" "$WORK/a.img" || return 1
  sync; echo "slot B = copy of slot A ($(uimage_name "$WORK/a.img"))"
}

# rearm IMG: one more trial boot of the kernel already in slot B; only the environment is written.
rearm() {
  check_env "$NORMAL" || return 1
  uimage_fits "$1" || return 1
  load_slot "$SLOT_A" "$WORK/a.img" && load_slot "$SLOT_B" "$WORK/b.img" || { echo "unreadable slot" >&2; return 1; }
  cmp -s "$1" "$WORK/b.img" || { echo "slot B does not hold $1" >&2; return 1; }
  if cmp -s "$WORK/a.img" "$WORK/b.img"; then echo "slot A holds the same kernel, nothing to try" >&2; return 1; fi
  set_bootcmd "$TRIAL" || return 1
  echo "armed: the next boot tries $(uimage_name "$WORK/b.img") once, every later one starts $(uimage_name "$WORK/a.img")"
}

[ "${TRIAL_KERNEL_LIB:-}" = 1 ] && return 0

[ "$(id -u)" -eq 0 ] || die "run as root"
grep -q '^mtd1: 00080000 00020000 "uboot_env"$' /proc/mtd && grep -q '^mtd7: 00a00000 00020000 "kernel_2"$' /proc/mtd \
  && grep -q '^mtd8: 02fc0000 00020000 "rootfs2"$' /proc/mtd || die "unexpected /proc/mtd layout, refusing"
ROOT=/; RUNNING="$(uname -r)"
WORK="$(mktemp -d /root/kernel-trial.XXXXXX)"; trap 'rm -rf "$WORK"' EXIT
case "${1:-} $#" in
  "--check 3") arm 1 "$(realpath "$2")" "$(realpath "$3")" ;;
  "arm 3") arm 0 "$(realpath "$2")" "$(realpath "$3")" ;;
  "disarm 1") check_env "$TRIAL"; set_bootcmd "$NORMAL"; echo "disarmed" ;;
  "promote 1") promote ;;
  "restore-backup 1") restore_backup ;;
  "rearm 2") rearm "$(realpath "$2")" ;;
  *) die "usage: $0 --check|arm <uImage> <modules.tar.gz> | disarm | promote | restore-backup | rearm <uImage>" ;;
esac
