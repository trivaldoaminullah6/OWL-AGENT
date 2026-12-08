package commands

import (
	"testing"

	"owl-agent/internal/backend"
)

func TestRouterResolutionAndConflicts(t *testing.T) {
	reg := NewRegistry()
	reg.SetAgentCommands([]backend.Command{
		{Name: "plan", Description: "Plan task", Source: "agy"},
		{Name: "model", Description: "Agent model command", Source: "agy"},
	})
	router := NewRouter(reg)

	tests := []struct {
		name           string
		input          string
		selectedSource Source
		wantKind       Kind
		wantName       string
		wantRaw        string
	}{
		{"plain prompt", "hello world", "", KindPrompt, "", ""},
		{"local clear", "/clear", "", KindLocal, "clear", ""},
		{"local quit alias", "/quit", "", KindLocal, "exit", ""},
		{"local all-md", "/all-md", "", KindLocal, "all-md", ""},
		{"local rules alias", "/rules", "", KindLocal, "all-md", ""},
		{"local skills alias", "/skills", "", KindLocal, "all-md", ""},
		{"local memory", "/memory", "", KindLocal, "memory", ""},
		{"local 9router", "/9router", "", KindLocal, "9router", ""},
		{"agent plan", "/plan build tui", "", KindAgent, "plan", "/plan build tui"},
		{"collision raw favors local", "/model", "", KindLocal, "model", ""},
		{"collision popup selects agent", "/model", SourceAgent, KindAgent, "model", "/model"},
		{"explicit agent prefix", "/agent:model foo", "", KindAgent, "model", "/model foo"},
		{"explicit local prefix", "/local:help", "", KindLocal, "help", ""},
		{"unknown command", "/plna", "", KindUnknown, "plna", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := router.Resolve(tc.input, tc.selectedSource)
			if got.Kind != tc.wantKind || got.Name != tc.wantName || got.RawCommand != tc.wantRaw {
				t.Fatalf("Resolve(%q, %q) = %+v, want kind=%v name=%q raw=%q",
					tc.input, tc.selectedSource, got, tc.wantKind, tc.wantName, tc.wantRaw)
			}
			if tc.wantKind == KindUnknown && len(got.Suggestions) == 0 {
				t.Fatalf("expected suggestions for unknown command %q", tc.input)
			}
		})
	}
}

func TestRegistrySuggestCollisionShowsBothLabels(t *testing.T) {
	reg := NewRegistry()
	reg.SetAgentCommands([]backend.Command{
		{Name: "model", Description: "Agent model", Source: "agy"},
		{Name: "goal", Description: "Run goal", Source: "agy"},
	})
	items := reg.Suggest("/model")
	if len(items) != 2 {
		t.Fatalf("expected 2 entries on /model collision, got %+v", items)
	}
	if items[0].Source != SourceLocal || items[1].Source != SourceAgent {
		t.Fatalf("expected local then agent order, got %+v", items)
	}
}
