// Read-only SMBus probe for the NAS: reads byte registers 0..15 of the given i2c addresses on
// /dev/i2c-0 (I2C_SLAVE_FORCE, no writes). Build on the workstation and run once on the NAS:
//
//	GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 go build -o /tmp/i2cprobe ./cmd/i2cprobe   (in backend/)
//	scp /tmp/i2cprobe nsa310:/tmp/ && ssh nsa310 "/tmp/i2cprobe 0x50 0x51 0x2e; rm /tmp/i2cprobe"
package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	i2cSlaveForce = 0x0706
	i2cSMBus      = 0x0720
	smbusRead     = 1
	smbusByteData = 2
)

type smbusArgs struct {
	rw   uint8
	cmd  uint8
	_    [2]byte
	size uint32
	data uintptr
}

func main() {
	f, err := os.OpenFile("/dev/i2c-0", os.O_RDWR, 0)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, a := range os.Args[1:] {
		addr, _ := strconv.ParseUint(a, 0, 8)
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), i2cSlaveForce, uintptr(addr)); e != 0 {
			fmt.Printf("0x%02x: slave: %v\n", addr, e)
			continue
		}
		fmt.Printf("0x%02x:", addr)
		for r := 0; r < 16; r++ {
			var buf [34]byte
			args := smbusArgs{rw: smbusRead, cmd: uint8(r), size: smbusByteData, data: uintptr(unsafe.Pointer(&buf[0]))}
			if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), i2cSMBus, uintptr(unsafe.Pointer(&args))); e != 0 {
				fmt.Printf(" r%x:ERR(%v)", r, e)
				if r == 0 {
					break
				}
				continue
			}
			fmt.Printf(" %02x", buf[0])
		}
		fmt.Println()
	}
}
