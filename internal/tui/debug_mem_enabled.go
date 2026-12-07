//go:build owldebug

package tui

import (
	"fmt"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
)

func debugMemReport() string {
	samples := []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}
	metrics.Read(samples)
	return fmt.Sprintf(
		"heap live: %s · heap objects: %s · runtime total: %s · RSS: %s · GC: %d · goroutines: %d",
		mib(samples[0].Value.Uint64()), mib(samples[1].Value.Uint64()),
		mib(samples[2].Value.Uint64()), mib(rssBytes()),
		samples[3].Value.Uint64(), runtime.NumGoroutine(),
	)
}

// rssBytes reads RSS from /proc/self/statm (field 2, in pages).
func rssBytes() uint64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	pages, _ := strconv.ParseUint(f[1], 10, 64)
	return pages * uint64(os.Getpagesize())
}

func mib(b uint64) string {
	return fmt.Sprintf("%.1fMiB", float64(b)/(1<<20))
}
