#!/bin/bash
# One-off hardware test (HW-07): can the NAS be powered on by a Wake-on-LAN magic packet
# after a clean shutdown? Run on a workstation in the same L2 network as the NAS (not on the NAS).
#   NAS=<ssh alias> scripts/debian/wol-test.sh
# Prerequisites (owner consent): package ethtool installed on the NAS; the owner is near the NAS
# and powers it on with the power button if the packet does not wake it.
# Writes: enables WoL "g" on the NAS NIC (not persistent) and SHUTS THE NAS DOWN. Nothing else.
# Background 2026-12-01: the PCF8563 RTC at i2c 0x51 does not answer (NAK, probe -ENXIO) and the
# SoC RTC (rtc-mv) has no wake output, so the RTC alarm cannot power the NAS on; WoL is the remaining path.
set -euo pipefail
NAS="${NAS:-nsa310}"
WAIT_OFF="${WAIT_OFF:-90}"   # seconds after ssh stops answering before the packet is sent
WAIT_ON="${WAIT_ON:-300}"    # seconds to wait for the NAS to come back

nas() { ssh -n -o ConnectTimeout=5 -o BatchMode=yes "$NAS" "$@"; }   # -n: do not eat the confirmation on stdin

ifc="$(nas "ip -o route show default | awk '{print \$5; exit}'")"
nas "command -v ethtool >/dev/null" || { echo "ethtool missing on the NAS (apt install ethtool, owner consent)" >&2; exit 1; }
mac="$(nas cat "/sys/class/net/$ifc/address")"
# r8169 restores the NIC's permanent address on shutdown (rtl_shutdown), and on the NSA310 that one
# is unprogrammed (00:00:00:00:00:30), not the address the system sets: wake both.
perm="$(nas "ethtool -P $ifc | awk '{print \$NF}'")"
nas_ip="$(nas "ip -o -4 addr show dev $ifc | awk '{print \$4; exit}'")"
nas_ip="${nas_ip%/*}"
bcast="$(ip -o -4 route get "$nas_ip" | awk '{for(i=1;i<NF;i++) if($i=="src"){print $(i+1); exit}}')"
[ -n "$bcast" ] || { echo "no route to the NAS" >&2; exit 1; }
bcast="${bcast%.*}.255"   # /24 home network; set BCAST to override
bcast="${BCAST:-$bcast}"

supports="$(nas "ethtool $ifc | awk -F': ' '/Supports Wake-on/{print \$2}'")"
echo "interface $ifc, supports Wake-on: ${supports:-?}"
case "$supports" in *g*) ;; *) echo "NIC does not offer magic-packet wake (g); stop." >&2; exit 1;; esac
nas "ethtool -s $ifc wol g"
now="$(nas "ethtool $ifc | awk -F': ' '/^[[:space:]]*Wake-on/{print \$2}'")"
echo "Wake-on now: $now"
[ "$now" = "g" ] || { echo "could not enable WoL" >&2; exit 1; }

read -r -p "Shut the NAS down now and try to wake it? Type 'yes': " ok
[ "$ok" = "yes" ] || { echo "aborted, NAS keeps running (WoL stays enabled until reboot)"; exit 0; }
nas "systemctl poweroff" || true
echo "waiting for the NAS to go away..."
for _ in $(seq 60); do nas true 2>/dev/null || break; sleep 5; done
echo "NAS is down; waiting ${WAIT_OFF}s so it is really off (check: LEDs off, link LED on the switch?)"
sleep "$WAIT_OFF"

python3 - "$bcast" "$mac" "$perm" <<'EOF'
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
for m in dict.fromkeys(sys.argv[2:]):
    pkt = b"\xff" * 6 + bytes.fromhex(m.replace(":", "")) * 16
    for dst in (sys.argv[1], "255.255.255.255"):
        for port in (9, 7):
            s.sendto(pkt, (dst, port))
print("magic packets sent (%d addresses) to %s" % (len(dict.fromkeys(sys.argv[2:])), sys.argv[1]))
EOF

end=$((SECONDS + WAIT_ON))
while [ "$SECONDS" -lt "$end" ]; do
  if nas true 2>/dev/null; then
    echo "RESULT: NAS woke up by Wake-on-LAN after $((SECONDS - end + WAIT_ON)) s"
    exit 0
  fi
  sleep 10
done
echo "RESULT: NAS did not wake within ${WAIT_ON}s - power it on with the button; WoL from soft-off does not work"
exit 2
