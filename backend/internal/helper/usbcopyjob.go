package helper

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// UsbCopyUnit is the oneshot unit of the COPY button (deploy/debian).
const UsbCopyUnit = "nsa310-copy.service"

// UsbCopyJob is the state of the last COPY backup. Result is "" (never ran
// since boot), "ok" or "failed"; Message is the last line the job printed
// (its last error when it failed).
type UsbCopyJob struct {
	Running bool   `json:"running"`
	Result  string `json:"result"`
	At      string `json:"at,omitempty"`
	Message string `json:"message,omitempty"`
}

// copyJob reads the state of nsa310-copy.service; nil when systemd cannot
// tell.
func (m *UsbManager) copyJob(ctx context.Context) *UsbCopyJob {
	if m.Run == nil {
		return nil
	}
	out, err := m.Run(ctx, "systemctl", "show", UsbCopyUnit, "--timestamp=unix",
		"--property=ActiveState,Result,InvocationID,ExecMainExitTimestamp")
	if err != nil {
		slog.Warn("helper: systemctl show copy unit", "err", err)
		return nil
	}
	p := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			p[k] = strings.TrimSpace(v)
		}
	}
	j := &UsbCopyJob{}
	switch p["ActiveState"] {
	case "activating", "active", "deactivating", "reloading":
		j.Running = true
	case "failed":
		j.Result = "failed"
	default:
		if p["InvocationID"] != "" {
			j.Result = "ok"
			if p["Result"] != "success" {
				j.Result = "failed"
			}
		}
	}
	if !j.Running && j.Result != "" {
		if s, ok := strings.CutPrefix(p["ExecMainExitTimestamp"], "@"); ok {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				j.At = time.Unix(n, 0).UTC().Format(time.RFC3339)
			}
		}
	}
	if id := p["InvocationID"]; id != "" && isHex(id) {
		j.Message = m.copyMessage(ctx, id, j.Result == "failed")
	}
	return j
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return len(s) <= 64
}

// copyMessage is the last line nsa310-copy printed in one run (the last
// error when wantErr).
func (m *UsbManager) copyMessage(ctx context.Context, id string, wantErr bool) string {
	out, err := m.Run(ctx, "journalctl", "_SYSTEMD_INVOCATION_ID="+id, "--output=cat", "--no-pager", "--quiet", "--lines=50")
	if err != nil {
		return ""
	}
	msg := ""
	for _, l := range strings.Split(string(out), "\n") {
		l, ok := strings.CutPrefix(strings.TrimSpace(l), "nsa310-copy: ")
		if !ok || l == "" {
			continue
		}
		if e, isErr := strings.CutPrefix(l, "ERROR: "); isErr {
			if wantErr {
				msg = e
				continue
			}
			l = e
		} else if wantErr && msg != "" {
			continue
		}
		msg = l
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// CopyInfo is the destination with the job state.
func (m *UsbManager) CopyInfo(ctx context.Context) (UsbCopyInfo, error) {
	i, err := m.Copy.Get(ctx)
	if err != nil {
		return i, err
	}
	i.Job = m.copyJob(ctx)
	return i, nil
}

// CopyRun starts the COPY backup as if the button was pressed.
func (m *UsbManager) CopyRun(ctx context.Context, actor string) (UsbCopyInfo, error) {
	i, err := m.CopyInfo(ctx)
	if err != nil {
		return i, err
	}
	if i.Dest == "" {
		return UsbCopyInfo{}, invalid("share", "Nejdřív nastavte cíl záloh a uložte ho.")
	}
	if i.Job != nil && i.Job.Running {
		return i, nil
	}
	if out, err := m.Run(ctx, "systemctl", "start", "--no-block", "--", UsbCopyUnit); err != nil {
		slog.Error("helper: start copy unit", "err", err, "out", string(out))
		return UsbCopyInfo{}, internalErr("Zálohu USB disku se nepodařilo spustit.")
	}
	slog.Info("helper: usb.copy.run", "user", actor)
	i.Job = &UsbCopyJob{Running: true}
	return i, nil
}
