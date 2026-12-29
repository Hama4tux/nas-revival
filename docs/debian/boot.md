# Debian 13 on the NSA310: kernel in NAND slots, system on the internal disk

Status: in use since 2026-11-25 – the NAS boots Debian unattended. The only NAND writes were
`kernel_2`, the first 10 MB of `rootfs2` and one `saveenv`; U-Boot itself (`uboot`), `kernel_1`
and `rootfs1` (stock firmware) are untouched. The serial adapter (CP2102) is attached to the
separate Live Ubuntu laptop, not to the dev VM.

## Layout

| Where | Offset / FS | Content |
|---|---|---|
| NAND `kernel_1` + `rootfs1` | 0xC80000 / 0x1680000 | stock ZyXEL firmware – last-resort fallback |
| NAND `kernel_2` | 0x4640000, 10 MB | **slot A**: current Debian kernel (uImage + appended `kirkwood-nsa310a.dtb`) |
| NAND `rootfs2` start | 0x5040000, 10 MB | **slot B**: previous known-good kernel |
| disk part 1 (30 GB) | ext4 `nasroot` | Debian 13 armel root |
| disk part 2 (1 GB) | swap `nasswap` | swap (256 MB RAM) |
| disk part 3 (rest) | ext4 `nasdata` | `/srv/data` (`nofail`) |
| USB stick (optional) | ext2 `boot` / ext4 `rootfs` | rescue only: kernels and an old frozen root copy; `/boot` is mounted with `nofail,x-systemd.device-timeout=10s` so the NAS boots without the stick |

NAND has one factory bad block at 0x2640000 (inside `rootfs1`); `nand read.e`/`write.e` skip bad blocks.

## Boot chain (saved U-Boot environment)

```
bootcmd   = run bootdeb
bootdeb   = setenv bootargs $(debargs); run slotA; run slotB; setenv bootargs $(stockargs); run stockboot
slotA     = mw.l 0x2000000 0 0x100; nand read.e 0x2000000 0x4640000 0xA00000; bootm 0x2000000
slotB     = mw.l 0x2000000 0 0x100; nand read.e 0x2000000 0x5040000 0xA00000; bootm 0x2000000
stockboot = nand read.e 0x2000000 $(kernel_addr) 0xA00000; bootm 0x2000000
debargs   = console=ttyS0,115200 root=PARTUUID=<nasroot PARTUUID> rootwait rw
stockargs = <original bootargs, unchanged>
```

Verified on the console: `bootm` on an invalid image prints "Bad Magic Number" (or a CRC error)
and returns, so the chain continues; the RAM header is cleared before each read so a stale image
from a warm reset is never booted. `kernel_addr` is overridden at runtime by the ZyXEL U-Boot
(stored 480000, effective 0xc80000) and was saved unchanged.

Stock U-Boot 1.1.4 notes: single-quoted values keep `;` and `$(…)` literally; console lines that
are too long are truncated ("Too many args"), so keep each `setenv` short; `nand erase` without
arguments erases the whole chip – always pass offset and size.

## Writing a kernel to a slot (from U-Boot)

```
usb start
ext2load usb 0:1 0x2000000 /uImage
iminfo 0x2000000
nand erase 0x4640000 0xA00000
nand write.e 0x2000000 0x4640000 0xA00000
```

Read back with `mw.l 0x2000000 0 0x100; nand read.e …; iminfo 0x2000000`.

## Writing a kernel to a slot (from Linux)

Qualified 2026-11-25. The kernel uses soft Hamming ECC (1 bit per 256 B, `eccpos` 40–63, non-SMC
byte order, `CONFIG_MTD_NAND_ECC_SW_HAMMING_SMC` unset), which is exactly what the stock U-Boot
`nandEcc=1bit` writes: all 128 pages of a U-Boot-written slot matched (`scripts/debian/ecc-check.py`
on a `nanddump -n -o` dump), Linux read both slots with 0 corrected / 0 failed bits, and erasing and
rewriting slot B from Linux produced a raw NAND image (data + OOB) identical to the one U-Boot wrote.

```
flash_erase /dev/mtd8 0 80            # slot B = first 10 MB of rootfs2 (80 × 128 KiB)
nandwrite -p /dev/mtd8 uImage
nanddump -l <size> -f check /dev/mtd8 # compare sha256 with uImage; check corrected_bits/ecc_failures
```

Slot A is `/dev/mtd7` (`kernel_2`). Only ever write one slot at a time and verify it before
touching the other one.

## Updating the kernel (scripts/debian/update-kernel.sh)

Slot A always holds the running kernel, slot B the previous good one. An update copies A to B (only when
B differs, verified by reading back), installs the new modules and writes the new kernel to A (verified):

```
scripts/debian/build-kernel.sh                 # workstation: output/kernel/uImage, modules-<release>.tar.gz
scp output/kernel/{uImage,modules-*.tar.gz,SHA256SUMS} scripts/debian/update-kernel.sh nsa310:/root/kernel/
ssh nsa310 /root/kernel/update-kernel.sh --check /root/kernel/uImage /root/kernel/modules-<release>.tar.gz
ssh nsa310 /root/kernel/update-kernel.sh /root/kernel/uImage /root/kernel/modules-<release>.tar.gz
```

Every build has its own release name (`LOCALVERSION`, default `-nr1`; raise it for the next build), so the
modules of the kernel in slot B are never overwritten and B can boot with its own modules. The script refuses
a modules tarball that is not exactly `usr/lib/modules/<release>/…` (the old `lib/…` format, links, `..`),
refuses to run when `/lib` is not the symlink to `usr/lib` and checks it again after extracting
(`tests/test_update_kernel.sh`). It does not reboot. A kernel that loads but hangs is not caught by the slot
chain: keep the console ready and boot B with `run slotB` from U-Boot. The update of 2026-11-26 was done by
hand with the steps below (and broke `/lib`).

Since 2026-12-25 the build checks the PGP signature of the source (`scripts/debian/kernel-signing-keys.gpg`) and
turns on kernel hardening, memory cgroups and cgroup BPF; `MemoryMax=` and `DevicePolicy=` of the services had no
effect before. `/etc/sysctl.d/60-nas-revival-hardening.conf` (from `deploy/debian/`) disables io_uring.

## Trial boot of a new kernel without the console (scripts/debian/trial-kernel.sh)

The running kernel in slot A stays untouched; the new one goes to
slot B and `bootcmd` is changed from Linux (`uboot-env.pl`, mtd1 backed up to `/root/uboot-env-backup` first and
read back after) so that it is tried once:

```
bootcmd = setenv bootcmd run bootdeb; saveenv; setenv bootargs $(debargs) panic=15; run slotB; run bootdeb
```

U-Boot saves the normal `bootcmd` before it starts the trial kernel: a panic reboots to slot A after 15 s, a hang
needs only a power cycle. Steps: `trial-kernel.sh --check <uImage> <modules>`, `arm`, reboot, check the system,
then `promote` (new kernel to A, old one to B). `disarm` cancels an armed trial. Remaining risk: a damaged
environment (bad CRC) should start the stock firmware; that path is not tested.
`restore-backup` copies A to B again after a failed trial.

First use 2026-12-25 with 6.12.123-nr1: the environment write from Linux worked, the kernel hung with nothing in the
journal, and a power cycle returned to slot A. Most likely cause: `bootm` copies the image to 0x8000 and this one ended at
0x641eac, but U-Boot itself runs at 0x600000-0x6cfee0 (6.12.119-nr1 ends at 0x5d5024). **The uImage data must not
exceed 0x5f8000 bytes**; the build and both update scripts now refuse a larger one. `qemu -kernel`
cannot show this, `scripts/debian/qemu-bootm.sh` does: it copies the image like `bootm` from a stub at 0x600000. The
same test kernel started when padded to the size of 6.12.119-nr1 and stayed silent at the size of 6.12.123-nr1.
6.12.123-nr2 has the same options but XZ compression (4.5 MB, ends at 0x45cb84); on 2026-12-29 it
booted on the NAS 3 times out of 3 (two reboots, one full power-off). `rearm <uImage>` repeats a trial without writing a slot.
Promoted the same day: slot A = 6.12.123-nr2, slot B = 6.12.119-nr1, booted from slot A. The QEMU kernel is the same source and
.config plus `ARCH_VERSATILE SERIAL_AMBA_PL011(_CONSOLE) PCI_VERSATILE SCSI_SYM53C8XX_2 BLK_DEV_SD`, without
`ARCH_MVEBU ARCH_ORION5X SOUND DRM WLAN MODULES`.

## Installing kernel modules

`/lib` is a symlink to `usr/lib` on Debian 13. The modules tarball of `build-kernel.sh` starts with
`lib/`, so extract it with `--keep-directory-symlink`, otherwise GNU tar replaces the symlink with a
directory and the system loses its dynamic loader (`/lib/ld-linux.so.3`): no program can start, SSH
resets, the next boot fails. Keep the old modules until the new kernel has booted:

```
tar -C / -czf modules-old-<version>.tar.gz usr/lib/modules/<version>
tar -C / --keep-directory-symlink -xzf modules-<version>.tar.gz
depmod -a <version>
```

If it happened anyway (2026-11-26): `scripts/debian/rescue/fix-lib-symlink.cmds` with
`uboot-session.py` boots slot B with `init=/usr/lib/ld-linux.so.3 -- /usr/bin/bash`, puts the symlink
back and moves the modules to `/usr/lib/modules`.

## Console access and recovery

`scripts/debian/uboot-session.py` stops autoboot (2 s) and runs commands from a file;
`scripts/debian/uboot-boot.py <PARTUUID>` boots the kernel from the USB stick (RAM only).
To return to the stock boot: `setenv bootcmd 'run stockboot'; saveenv` (or the original
`nand read.e 0x2000000 $(kernel_addr) 0xA00000; bootm 0x2000000`). Copies of the environment
before the change are kept outside git (`nas-revival-backup/`).
