//go:build owldebug

package tui

import (
	"strings"
	"testing"

	"owl-agent/internal/backend/mock"
)

func TestDebugMemCommandOutput(t *testing.T) {
	b := mock.New()
	m := newTestModel(b)
	m.dispatchSubmit(submitAction{Submitted: true, Text: "/debug mem"})
	view := m.chat.View()
	for _, want := range []string{"heap live:", "RSS:", "goroutines:"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in /debug mem output:\n%s", want, view)
		}
	}
}
