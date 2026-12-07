package tui

import (
	"fmt"
	"testing"
	"time"

	"owl-agent/internal/backend"
)

func newChatWithEntries(n int) ChatModel {
	c := NewChatModel(NewTheme("dark", false), 100, 32)
	inTok, outTok := 120, 48
	usage := &backend.TokenUsage{Input: &inTok, Output: &outTok}

	for i := 0; i < n; i++ {
		switch i % 5 {
		case 0:
			c.AddUser(fmt.Sprintf("Tolong analisa dan ubah file internal/pkg/mod_%d.go", i))
		case 1:
			c.AppendThought("Memeriksa struktur paket dan dependensi...")
			c.FinishStreaming(false)
		case 2:
			c.UpsertToolCall(fmt.Sprintf("tc-%d", i), "read_file", "internal/tui/chat.go", "completed", "{}", "line 1\nline 2\nline 3")
		case 3:
			c.AddDiff("internal/tui/chat.go", "@@ -10,2 +10,3 @@\n-oldLine()\n+newLine()\n+extraLine()")
		case 4:
			c.AppendAssistant("Berikut ringkasan perubahan:\n\n```go\nfunc ok() bool { return true }\n```\n\n- Langkah selesai.")
			c.FinishTurn(false, 250*time.Millisecond, usage)
		}
	}
	// Leave an active streaming entry at the tail so spinner/streaming paths exercise live timeline updates.
	c.UpsertToolCall("tc-active", "run_command", "go test ./...", "running", "{}", "")
	return c
}

func BenchmarkSpinnerTick(b *testing.B) {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	for _, n := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			c := newChatWithEntries(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				c.SetSpinnerFrame(frames[i%len(frames)])
			}
		})
	}
}

func BenchmarkAppendAssistant(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			c := newChatWithEntries(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				c.AppendAssistant("kata ")
				if i%100 == 99 {
					c.FinishTurn(false, 100*time.Millisecond, nil)
				}
			}
		})
	}
}

func BenchmarkAppendAssistantThrottled(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			c := newChatWithEntries(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				c.AppendAssistantNoRefresh("kata ")
				if i%16 == 15 {
					c.Flush()
				}
			}
		})
	}
}
