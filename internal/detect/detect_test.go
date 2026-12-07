package detect

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"owl-agent/internal/config"
)

func writeFakeCLI(t *testing.T, dir, name, script string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDetectAllCombinations(t *testing.T) {
	t.Run("both ready", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "agy", `
if [ "$1" = "--version" ]; then echo "1.5.25"; exit 0; fi
if [ "$1" = "usage" ]; then echo '{"status":"SUCCESS"}'; exit 0; fi
exit 1`)
		writeFakeCLI(t, dir, "claude", `
if [ "$1" = "--version" ]; then echo "2.1.0"; exit 0; fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then echo "Logged in"; exit 0; fi
exit 1`)

		res := DetectAllWithTimeout(context.Background(), 2*time.Second, config.Config{}, "", "")
		if len(res) != 2 {
			t.Fatalf("len=%d, want 2", len(res))
		}
		if res[0].Status != StatusReady || res[0].Version != "1.5.25" {
			t.Fatalf("unexpected agy status: %+v", res[0])
		}
		if res[1].Status != StatusReady || res[1].Version != "2.1.0" {
			t.Fatalf("unexpected claude status: %+v", res[1])
		}
	})

	t.Run("one ready one missing", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "agy", `
if [ "$1" = "--version" ]; then echo "1.5.25"; exit 0; fi
echo '{"status":"SUCCESS"}'
`)
		res := DetectAllWithTimeout(context.Background(), 2*time.Second, config.Config{}, "", "")
		if res[0].Status != StatusReady || res[1].Status != StatusMissing {
			t.Fatalf("expected [ready, missing], got [%s, %s]", res[0].Status, res[1].Status)
		}
	})

	t.Run("unauthenticated and timeout", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "agy", `
if [ "$1" = "--version" ]; then echo "1.5.25"; exit 0; fi
echo "not logged in" >&2
exit 1
`)
		writeFakeCLI(t, dir, "claude", `
exec /bin/sleep 2
`)
		res := DetectAllWithTimeout(context.Background(), 150*time.Millisecond, config.Config{}, "", "")
		if res[0].Status != StatusUnauthenticated {
			t.Fatalf("expected agy unauthenticated, got %+v", res[0])
		}
		if res[1].Status != StatusTimeout {
			t.Fatalf("expected claude timeout, got %+v", res[1])
		}
	})

	t.Run("zero ready", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		res := DetectAllWithTimeout(context.Background(), 500*time.Millisecond, config.Config{}, "", "")
		if res[0].Status != StatusMissing || res[1].Status != StatusMissing {
			t.Fatalf("expected both missing, got [%s, %s]", res[0].Status, res[1].Status)
		}
	})

	t.Run("claude loggedIn false with exit 0", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "claude", `
if [ "$1" = "--version" ]; then echo "2.1.327"; exit 0; fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then echo '{"loggedIn":false}'; exit 0; fi
exit 1`)
		res := DetectAllWithTimeout(context.Background(), 500*time.Millisecond, config.Config{}, "", "")
		if res[1].Status != StatusUnauthenticated {
			t.Fatalf("expected claude unauthenticated when loggedIn=false, got %+v", res[1])
		}
	})

	t.Run("agy stderr glog does not corrupt json stdout", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "agy", `
if [ "$1" = "--version" ]; then echo "1.5.25"; exit 0; fi
if [ "$1" = "usage" ]; then
  echo "I1207 08:48:07.867100 37 server.go:2994] Starting language server process" >&2
  echo '{"status":"SUCCESS"}'
  exit 0
fi
exit 1`)
		res := DetectAllWithTimeout(context.Background(), 2*time.Second, config.Config{}, "", "")
		if res[0].Status != StatusReady || res[0].Version != "1.5.25" {
			t.Fatalf("expected agy ready with stderr noise ignored, got %+v", res[0])
		}
	})

	t.Run("agy timeout kills process group and remains selectable", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		writeFakeCLI(t, dir, "agy", `
if [ "$1" = "--version" ]; then echo "1.5.25"; exit 0; fi
if [ "$1" = "usage" ]; then
  /bin/sleep 5 &
  wait
fi
exit 0`)
		start := time.Now()
		res := DetectAllWithTimeout(context.Background(), 150*time.Millisecond, config.Config{}, "", "")
		elapsed := time.Since(start)
		if elapsed >= time.Second {
			t.Fatalf("expected timeout probe to return promptly without pipe hang, took %v", elapsed)
		}
		if res[0].Status != StatusTimeout || res[0].Version != "1.5.25" || !res[0].Selectable() {
			t.Fatalf("unexpected agy timeout status: %+v (selectable=%v)", res[0], res[0].Selectable())
		}
	})
}
