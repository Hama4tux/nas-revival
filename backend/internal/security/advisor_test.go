package security

import (
	"testing"
	"time"

	"nas-revival/backend/internal/nfs"
	"nas-revival/backend/internal/smb"
	"nas-revival/backend/internal/tlscert"
)

var now = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func byID(fs []Finding) map[string]Finding {
	m := map[string]Finding{}
	for _, x := range fs {
		m[x.ID] = x
	}
	return m
}

func cert(notAfter time.Time, self bool) *tlscert.Info {
	return &tlscert.Info{NotAfter: notAfter.Format(time.RFC3339), SelfSigned: self}
}

func TestEvaluateHealthy(t *testing.T) {
	fs := Evaluate(Input{Now: now,
		SSH:         &SSH{Running: true, RootLogin: "prohibit-password"},
		SMB:         &SMB{Enabled: true, MinProtocol: smb.ProtoSMB3},
		NFS:         &NFS{Enabled: true, Exports: []nfs.Export{{Share: "data", Clients: []nfs.Client{{Host: "192.168.1.0/24"}, {Host: "fd00::5"}}}}},
		TLS:         cert(now.Add(365*24*time.Hour), false),
		Accounts:    &Accounts{NASAdmins: 1},
		Firewall:    &Firewall{Supported: true, Enabled: true},
		Updates:     &Updates{CheckedAt: &now},
		KernelBuilt: &now,
	})
	for _, x := range fs {
		if x.Status != StatusOK {
			t.Errorf("%s: %s", x.ID, x.Status)
		}
	}
}

func TestEvaluateFindings(t *testing.T) {
	fs := Evaluate(Input{Now: now,
		SSH:            &SSH{Running: true, RootLogin: "yes", PasswordAuth: true, SftpGroups: 1},
		SMB:            &SMB{Enabled: true, MinProtocol: smb.ProtoSMB2},
		NFS:            &NFS{Enabled: true, Exports: []nfs.Export{{Share: "data", Clients: []nfs.Client{{Host: "203.0.113.7"}}}}},
		TLS:            cert(now.Add(10*24*time.Hour), true),
		Accounts:       &Accounts{NASAdmins: 0, RecoveryAdmin: true},
		BlockedClients: 2,
		Firewall:       &Firewall{Supported: true},
		Updates:        &Updates{Security: 2, Other: 3},
	})
	want := map[string]string{
		"ssh.rootPassword": StatusCrit, "ssh.passwordAuth": StatusWarn, "smb.protocol": StatusInfo,
		"nfs.publicClient": StatusWarn, "tls.expiry": StatusWarn, "tls.selfSigned": StatusInfo,
		"accounts.recoveryOnly": StatusWarn, "login.blocked": StatusWarn, "firewall.off": StatusWarn,
		"updates.pending": StatusWarn, "updates.stale": StatusWarn,
	}
	m := byID(fs)
	for id, st := range want {
		if m[id].Status != st {
			t.Errorf("%s: %s, want %s", id, m[id].Status, st)
		}
	}
	if fs[0].ID != "ssh.rootPassword" {
		t.Errorf("worst first: %v", fs[0])
	}
	if m["tls.expiry"].Params["days"] != "10" || m["nfs.publicClient"].Params["exports"] != "data → 203.0.113.7" {
		t.Errorf("params: %v %v", m["tls.expiry"].Params, m["nfs.publicClient"].Params)
	}
	for _, x := range fs {
		if x.ID != "login.blocked" && x.ID != "kernel.old" && x.Fix == "" {
			t.Errorf("%s has no fix link", x.ID)
		}
	}
}

func TestEvaluateEdges(t *testing.T) {
	m := byID(Evaluate(Input{Now: now,
		SSH: &SSH{Running: false, RootLogin: "yes", PasswordAuth: true},
		SMB: &SMB{Enabled: false, MinProtocol: smb.ProtoSMB2},
		NFS: &NFS{Enabled: false, Exports: []nfs.Export{{Share: "x", Clients: []nfs.Client{{Host: "8.8.8.8"}}}}},
		TLS: cert(now, false), Accounts: &Accounts{NASAdmins: 2, RecoveryAdmin: true},
	}))
	for id, st := range map[string]string{"ssh.rootPassword": StatusOK, "ssh.passwordAuth": StatusOK, "smb.protocol": StatusOK,
		"nfs.publicClient": StatusOK, "tls.expiry": StatusCrit, "accounts.recoveryOnly": StatusInfo} {
		if m[id].Status != st {
			t.Errorf("%s: %s, want %s", id, m[id].Status, st)
		}
	}
	if pw := byID(Evaluate(Input{Now: now, SSH: &SSH{Running: true, PasswordAuth: true}}))["ssh.passwordAuth"]; pw.Status != StatusInfo {
		t.Errorf("password auth without SFTP users: %s", pw.Status)
	}
	unknown := byID(Evaluate(Input{Now: now}))
	for _, id := range []string{"ssh.rootPassword", "smb.protocol", "nfs.publicClient", "tls.expiry", "accounts.recoveryOnly"} {
		if unknown[id].Status != StatusUnknown {
			t.Errorf("%s without input: %s", id, unknown[id].Status)
		}
	}
}

func TestFirewallCheck(t *testing.T) {
	cases := []struct {
		in   *Firewall
		want string
	}{
		{nil, StatusUnknown},
		{&Firewall{Supported: true}, StatusWarn},
		{&Firewall{Supported: true, Enabled: true}, StatusOK},
		{&Firewall{}, StatusOK},
	}
	for _, c := range cases {
		got := firewallCheck(c.in)
		if got.Status != c.want || got.ID != "firewall.off" || got.Fix != "#/system/security" {
			t.Errorf("%+v: %+v", c.in, got)
		}
	}
}

func TestUpdatesChecks(t *testing.T) {
	old, fresh := now.Add(-8*24*time.Hour), now.Add(-time.Hour)
	cases := []struct {
		u              *Updates
		pending, stale string
	}{
		{nil, StatusUnknown, StatusUnknown},
		{&Updates{CheckedAt: &fresh}, StatusOK, StatusOK},
		{&Updates{CheckedAt: &fresh, Other: 4}, StatusInfo, StatusOK},
		{&Updates{CheckedAt: &old, Security: 1, Other: 4}, StatusWarn, StatusWarn},
	}
	for i, c := range cases {
		m := byID(Evaluate(Input{Now: now, Updates: c.u}))
		if m["updates.pending"].Status != c.pending || m["updates.stale"].Status != c.stale || m["updates.pending"].Fix != FixUpdates {
			t.Errorf("%d: %+v %+v", i, m["updates.pending"], m["updates.stale"])
		}
	}
	m := byID(Evaluate(Input{Now: now, Updates: &Updates{CheckedAt: &old, Security: 1, Other: 4}}))
	if m["updates.pending"].Params["total"] != "5" || m["updates.pending"].Params["security"] != "1" || m["updates.stale"].Params["days"] != "8" {
		t.Errorf("params %v %v", m["updates.pending"].Params, m["updates.stale"].Params)
	}
}

func TestKernelCheck(t *testing.T) {
	for v, want := range map[string]string{
		"#1 PREEMPT Fri Nov 27 14:44:20 CET 2026":   "2026-11-27",
		"#1 PREEMPT Sat Dec  5 08:00:00 UTC 2026\n": "2026-12-05",
		"#1 SMP Debian 6.12.1-1 (2026-01-01)":       "",
		"":                                          "",
	} {
		got, ok := KernelBuildTime(v)
		if ok != (want != "") || (ok && got.Format("2006-01-02") != want) {
			t.Errorf("%q: %v %v", v, got, ok)
		}
	}
	fresh, old := now.Add(-44*24*time.Hour), now.Add(-46*24*time.Hour)
	for _, c := range []struct {
		built        *time.Time
		status, days string
	}{{nil, StatusUnknown, ""}, {&fresh, StatusOK, "44"}, {&old, StatusWarn, "46"}} {
		k := byID(Evaluate(Input{Now: now, KernelBuilt: c.built}))["kernel.old"]
		if k.Status != c.status || k.Params["days"] != c.days {
			t.Errorf("%v: %+v", c.built, k)
		}
	}
}
