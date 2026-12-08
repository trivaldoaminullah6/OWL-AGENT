package commands

import (
	"sort"
	"strings"

	"owl-agent/internal/backend"
)

// Source identifies where a slash command originates.
type Source string

const (
	SourceLocal Source = "local"
	SourceAgent Source = "agent"
)

// Entry describes one command shown in autocomplete and /help.
type Entry struct {
	Name        string
	Description string
	Source      Source
	Badge       string // optional display label (e.g. "agy", "claude"); defaults to Source
}

// SourceBadge returns the display badge for Entry.
func (e Entry) SourceBadge() string {
	if e.Badge != "" {
		return e.Badge
	}
	return string(e.Source)
}

// Registry maintains built-in TUI commands and dynamic backend agent commands.
type Registry struct {
	local []Entry
	agent []Entry
}

// NewRegistry returns a Registry pre-populated with all built-in TUI commands.
func NewRegistry() *Registry {
	return &Registry{
		local: []Entry{
			{Name: "ai-tool", Description: "Select or inspect active AI CLI backend", Source: SourceLocal},
			{Name: "clear", Description: "Start a fresh session and clear chat view", Source: SourceLocal},
			{Name: "resume", Description: "List and load a previous session", Source: SourceLocal},
			{Name: "model", Description: "Switch model, thinking level, or mode", Source: SourceLocal},
			{Name: "usage", Description: "Show account quota limits", Source: SourceLocal},
			{Name: "theme", Description: "Switch TUI color theme", Source: SourceLocal},
			{Name: "copy", Description: "Copy last assistant response to clipboard", Source: SourceLocal},
			{Name: "all-md", Description: "Kelola all-md: import, hapus, all-aktif / pilih skill (alias: /rules, /skills)", Source: SourceLocal},
			{Name: "memory", Description: "Kelola memori switch /ai-tool (preview, pin, goal, clear, compact)", Source: SourceLocal},
			{Name: "9router", Description: "Manage 9Router gateway (activate/deactivate & interface)", Source: SourceLocal},
			{Name: "help", Description: "Show local and agent slash commands", Source: SourceLocal},
			{Name: "debug", Description: "Show active debug log path", Source: SourceLocal},
			{Name: "exit", Description: "Exit owl-agent cleanly (alias: /quit)", Source: SourceLocal},
		},
	}
}

// SetAgentCommands replaces the dynamic agent/skill command list from the active backend.
func (r *Registry) SetAgentCommands(cmds []backend.Command) {
	out := make([]Entry, 0, len(cmds))
	for _, c := range cmds {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" {
			continue
		}
		badge := strings.TrimSpace(c.Source)
		if badge == "" {
			badge = string(SourceAgent)
		}
		out = append(out, Entry{
			Name:        name,
			Description: strings.TrimSpace(c.Description),
			Source:      SourceAgent,
			Badge:       badge,
		})
	}
	r.agent = out
}

// All returns all registered local and agent commands (local first).
func (r *Registry) All() []Entry {
	out := make([]Entry, 0, len(r.local)+len(r.agent))
	out = append(out, r.local...)
	out = append(out, r.agent...)
	return out
}

func (r *Registry) hasLocal(name string) (Entry, bool) {
	switch name {
	case "quit":
		name = "exit"
	case "rules", "skills":
		name = "all-md"
	}
	for _, e := range r.local {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

func (r *Registry) hasAgent(name string) (Entry, bool) {
	for _, e := range r.agent {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

// Suggest returns matching commands for autocomplete. When both local and agent
// share a name, both entries are returned with their respective Source labels.
func (r *Registry) Suggest(prefix string) []Entry {
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(prefix), "/"))
	if idx := strings.IndexAny(q, " \t"); idx >= 0 {
		q = q[:idx]
	}

	var explicitSource Source
	if strings.HasPrefix(q, "local:") {
		explicitSource = SourceLocal
		q = strings.TrimPrefix(q, "local:")
	} else if strings.HasPrefix(q, "agent:") {
		explicitSource = SourceAgent
		q = strings.TrimPrefix(q, "agent:")
	}

	var matches []Entry
	for _, e := range r.All() {
		if explicitSource != "" && e.Source != explicitSource {
			continue
		}
		if q == "" || strings.HasPrefix(strings.ToLower(e.Name), q) || strings.Contains(strings.ToLower(e.Name), q) {
			matches = append(matches, e)
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		pi := strings.HasPrefix(strings.ToLower(matches[i].Name), q)
		pj := strings.HasPrefix(strings.ToLower(matches[j].Name), q)
		if pi != pj {
			return pi
		}
		if matches[i].Name == matches[j].Name {
			return matches[i].Source == SourceLocal
		}
		return matches[i].Name < matches[j].Name
	})
	return matches
}
