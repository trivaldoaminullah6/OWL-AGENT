//go:build !owldebug

package tui

func debugMemReport() string {
	return "Perintah /debug mem hanya tersedia pada build dev (make build-debug)."
}
