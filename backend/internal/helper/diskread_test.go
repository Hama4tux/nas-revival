package helper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nas-revival/backend/internal/diskpower"
	"nas-revival/backend/internal/smart"
)

// diskReadClient serves a DiskReadManager for sda over a real socket.
func diskReadClient(t *testing.T, m *DiskReadManager) *Client {
	t.Helper()
	m.Devices = func() []string { return []string{"sda"} }
	sock := filepath.Join(t.TempDir(), "h.sock")
	ln, err := Listen(sock, -1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Serve(ctx, ln, uint32(os.Getuid()), &Dispatcher{DiskRead: m}); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &Client{Socket: sock}
}

func TestSmartReadOverSocket(t *testing.T) {
	c := diskReadClient(t, &DiskReadManager{
		Summary: func(_ context.Context, dev string) ([]byte, error) {
			return []byte(`{"model_name":"` + dev + `", "smart_status":{"passed":true}}`), nil
		},
		Detail: func(context.Context, string) ([]byte, error) { return []byte(`{"model_name":"detail"}`), nil },
	})
	ctx := context.Background()
	raw, err := c.SmartRead(ctx, "sda", false)
	if d := smart.Parse("sda", raw); err != nil || d.Health != "passed" || *d.Model != "sda" {
		t.Fatalf("%s %v", raw, err)
	}
	if raw, err := c.SmartRead(ctx, "sda", true); err != nil || string(raw) != `{"model_name":"detail"}` {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestDiskReadOnlyKnownDisks(t *testing.T) {
	ran := false
	run := func(context.Context, string) ([]byte, error) { ran = true; return []byte(`{}`), nil }
	c := diskReadClient(t, &DiskReadManager{Summary: run, Detail: run,
		Power: func(context.Context, string) diskpower.Live { ran = true; return diskpower.Live{} }})
	for _, dev := range []string{"", "sdb", "sda1", "mtdblock0", "../sda", "/dev/sda", "sda -t long", "-a"} {
		if _, err := c.SmartRead(context.Background(), dev, false); err == nil || err.(*Error).Field != "device" {
			t.Errorf("smart.read %q: %v", dev, err)
		}
		if _, err := c.DiskPowerState(context.Background(), dev); err == nil || err.(*Error).Field != "device" {
			t.Errorf("disk.powerState %q: %v", dev, err)
		}
	}
	if err := c.Call(context.Background(), "smart.read", map[string]any{"device": "sda", "args": "-t"}, nil); err == nil {
		t.Error("unknown argument accepted")
	}
	if ran {
		t.Error("a refused request reached the disk")
	}
}

func TestSmartReadErrors(t *testing.T) {
	var out []byte
	var fail error
	c := diskReadClient(t, &DiskReadManager{Summary: func(context.Context, string) ([]byte, error) { return out, fail }})
	fail = smart.ErrUnavailable
	if _, err := c.SmartRead(context.Background(), "sda", false); !errors.Is(err, smart.ErrUnavailable) {
		t.Fatalf("missing smartctl: %v", err)
	}
	out, fail = []byte("garbage"), nil
	if _, err := c.SmartRead(context.Background(), "sda", false); err == nil || errors.Is(err, smart.ErrUnavailable) {
		t.Fatalf("garbage: %v", err)
	}
}

func TestDiskPowerStateOverSocket(t *testing.T) {
	level, sup := 254, true
	at := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	c := diskReadClient(t, &DiskReadManager{Power: func(context.Context, string) diskpower.Live {
		return diskpower.Live{State: diskpower.StateActive, CheckedAt: at, APMSupported: &sup, APMLevel: &level}
	}})
	l, err := c.DiskPowerState(context.Background(), "sda")
	if err != nil || l.State != diskpower.StateActive || !l.CheckedAt.Equal(at) || *l.APMLevel != 254 || !*l.APMSupported {
		t.Fatalf("%+v %v", l, err)
	}
}
