package helper

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"

	"nas-revival/backend/internal/diskpower"
	"nas-revival/backend/internal/smart"
)

// Reading SMART and the power state needs raw access to the disk, which equals
// root: group disk can rewrite the system. The web process therefore has none
// and asks for the two readings here (ops smart.read, disk.powerState). Neither
// wakes a sleeping disk.

// diskNameRe is a whole SATA/USB disk, never a partition.
var diskNameRe = regexp.MustCompile(`^sd[a-z]{1,2}$`)

// DiskReadManager runs the read-only disk queries.
type DiskReadManager struct {
	// Devices lists the kernel names of the disks that may be read.
	Devices func() []string
	// Summary and Detail return smartctl's JSON output.
	Summary, Detail smart.Runner
	// Power reads the power state and APM.
	Power func(ctx context.Context, device string) diskpower.Live
}

func (m *DiskReadManager) check(device string) error {
	if !diskNameRe.MatchString(device) || !slices.Contains(m.Devices(), device) {
		return invalid("device", "Disk nebyl nalezen.")
	}
	return nil
}

// Smart returns smartctl's JSON output for a disk, unparsed.
func (m *DiskReadManager) Smart(ctx context.Context, device string, detail bool) (json.RawMessage, error) {
	if err := m.check(device); err != nil {
		return nil, err
	}
	run := m.Summary
	if detail {
		run = m.Detail
	}
	out, err := run(ctx, device)
	if errors.Is(err, smart.ErrUnavailable) {
		return nil, &Error{Code: CodeNotInstalled, Message: "Nástroj smartctl nelze spustit."}
	}
	if err != nil || !json.Valid(out) {
		slog.Warn("helper: smart.read failed", "device", device, "err", err)
		return nil, internalErr("Disk odmítl příkaz SMART.")
	}
	return out, nil
}

// PowerState returns the drive's current power state.
func (m *DiskReadManager) PowerState(ctx context.Context, device string) (diskpower.Live, error) {
	if err := m.check(device); err != nil {
		return diskpower.Live{}, err
	}
	return m.Power(ctx, device), nil
}

// handleDiskRead runs the read-only disk operations.
func (d *Dispatcher) handleDiskRead(ctx context.Context, req request) (any, error) {
	if req.Op == "disk.powerState" {
		var a struct {
			Device string `json:"device"`
		}
		if err := decodeArgs(req.Args, &a); err != nil {
			return nil, err
		}
		return d.DiskRead.PowerState(ctx, a.Device)
	}
	var a struct {
		Device string `json:"device"`
		Detail bool   `json:"detail"`
	}
	if err := decodeArgs(req.Args, &a); err != nil {
		return nil, err
	}
	return d.DiskRead.Smart(ctx, a.Device, a.Detail)
}
