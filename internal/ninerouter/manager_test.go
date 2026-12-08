package ninerouter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompareSemverAndMenuItems(t *testing.T) {
	if compareSemver("0.5.128", "0.5.119") <= 0 {
		t.Fatalf("expected 0.5.128 > 0.5.119")
	}
	if compareSemver("0.5.119", "0.5.119") != 0 {
		t.Fatalf("expected 0.5.119 == 0.5.119")
	}
	if compareSemver("0.5.118", "0.5.119") >= 0 {
		t.Fatalf("expected 0.5.118 < 0.5.119")
	}

	snap := Snapshot{
		Status:    StatusActive,
		Version:   "0.5.119",
		ServerURL: "http://localhost:20128",
	}
	items := snap.MenuItems()
	if len(items) != 4 {
		t.Fatalf("expected 4 items without update, got %d", len(items))
	}
	if items[0].Action != ActionWebUI || items[3].Action != ActionExit {
		t.Fatalf("unexpected menu order: %+v", items)
	}

	snap.LatestVersion = "0.5.128"
	items = snap.MenuItems()
	if len(items) != 5 {
		t.Fatalf("expected 5 items with update, got %d", len(items))
	}
	if items[0].Action != ActionUpdate {
		t.Fatalf("expected update first, got %+v", items[0])
	}
}

func TestCleanTerminalLineStripsANSI(t *testing.T) {
	raw := "\r\x1b[32m🚀 Server: http://localhost:20128\x1b[0m\n"
	got := cleanTerminalLine(raw)
	want := "🚀 Server: http://localhost:20128"
	if got != want {
		t.Fatalf("cleanTerminalLine = %q, want %q", got, want)
	}
}

func TestManagerProbeAndUpdateCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"0.5.128"}`))
	}))
	defer srv.Close()

	m := NewManager()
	m.lookPathFn = func(string) (string, error) { return "/usr/local/bin/9router", nil }
	m.dialPortFn = func(int) bool { return false }
	m.version = "0.5.119"

	snap := m.Probe()
	if !snap.Installed || snap.Status != StatusInactive {
		t.Fatalf("unexpected probe snapshot: %+v", snap)
	}

	m.dialPortFn = func(int) bool { return true }
	snap = m.Probe()
	if snap.Status != StatusActive || snap.ServerURL != "http://localhost:20128" {
		t.Fatalf("expected active snapshot, got %+v", snap)
	}

	snap = m.SetLatestVersion("v0.5.128")
	if snap.LatestVersion != "0.5.128" {
		t.Fatalf("expected latest 0.5.128, got %q", snap.LatestVersion)
	}
	snap = m.SetLatestVersion("0.5.119")
	if snap.LatestVersion != "" {
		t.Fatalf("expected empty latest when equal, got %q", snap.LatestVersion)
	}
	_ = context.Background()
}
