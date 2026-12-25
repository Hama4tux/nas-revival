#!/bin/bash
# Boot an ARMv5 test kernel in QEMU the way the stock U-Boot does it, to catch what `qemu -kernel` cannot:
# a stub at 0x600000 (where U-Boot runs on the NSA310) copies the image from 0x2000000 to 0x8000 and jumps to it
# with ATAGs at 0x100. An image that reaches 0x600000 overwrites the stub, as 6.12.123-nr1 did with U-Boot.
# The kernel must be built for ARCH_VERSATILE with the options of build-kernel.sh (docs/debian/boot.md).
# Usage: qemu-bootm.sh <zImage> <versatile-pb.dtb> <root.img> <serial.log> [seconds]
#   PAD_TO=<bytes>  pad the image to this size (to reproduce a too large one)
#   QEMU=<binary>   QEMU_DATA=<dir>  SNAPSHOT=1 = leave root.img unchanged
set -euo pipefail
[ $# -ge 4 ] || { sed -n 2,11p "$0" >&2; exit 2; }
W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
cat "$1" "$2" > "$W/image"
if [ -n "${PAD_TO:-}" ]; then
  n=$((PAD_TO - $(stat -c %s "$W/image"))); [ "$n" -ge 0 ] || { echo "image is already larger than PAD_TO" >&2; exit 2; }
  head -c "$n" /dev/zero | tr '\0' '\377' >> "$W/image"
fi
SIZE="$(stat -c %s "$W/image")"
printf 'image %d bytes, ends at 0x%x in RAM (U-Boot 0x600000)\n' "$SIZE" $((0x8000 + SIZE))
cat > "$W/stub.S" <<'S'
  .arm
  .globl _start
_start:
  ldr r3, =0x2000000
  ldr r4, =0x8000
  ldr r5, =IMAGE_END
1: ldr r6, [r3], #4
  str r6, [r4], #4
  cmp r4, r5
  blo 1b
  mov r0, #0
  ldr r1, =387        @ versatilepb
  mov r2, #0x100
  ldr pc, =0x8000
  .ltorg
S
arm-linux-gnueabi-gcc -march=armv5te -nostdlib -Wl,-Ttext=0x600000 -Wl,--build-id=none -DIMAGE_END=$((0x8000 + SIZE)) -o "$W/stub.elf" "$W/stub.S"
arm-linux-gnueabi-objcopy -O binary -j .text "$W/stub.elf" "$W/stub"
python3 -I - "$W/atags" <<'PY'
import struct, sys
cmd = b'console=ttyAMA0 root=/dev/sda rw rootwait panic=15\0'
cmd += bytes(-len(cmd) % 4)
def tag(t, d=b''): return struct.pack('<II', 2 + len(d) // 4, t) + d
open(sys.argv[1], 'wb').write(tag(0x54410001, struct.pack('<III', 0, 4096, 0)) + tag(0x54410002, struct.pack('<II', 256 << 20, 0))
                              + tag(0x54410009, cmd) + bytes(8))
PY
rc=0
timeout "${5:-600}" "${QEMU:-qemu-system-arm}" ${QEMU_DATA:+-L "$QEMU_DATA"} -audiodev none,id=a -M versatilepb,audiodev=a -m 256 \
  -nodefaults -display none -serial stdio -no-reboot -net none ${SNAPSHOT:+-snapshot} \
  -device loader,file="$W/image",addr=0x2000000,force-raw=on -device loader,file="$W/atags",addr=0x100,force-raw=on \
  -device loader,file="$W/stub",addr=0x600000,force-raw=on -device loader,addr=0x600000,cpu-num=0 \
  -drive file="$3",format=raw,if=scsi </dev/null >"$4" 2>&1 || rc=$?
echo "qemu exit $rc (124 = still running at the time limit), $(wc -c < "$4") bytes on the console"
