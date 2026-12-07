package commands

import (
	"sort"
	"strings"
)

// Kind represents how a slash input was classified.
type Kind int

const (
	KindPrompt Kind = iota // Regular non-slash user prompt
	KindLocal              // Handled locally by TUI
	KindAgent              // Forwarded verbatim to ACP session/prompt
	KindUnknown            // Unrecognized slash command (never silently sent)
)

// Resolution describes the router output for user input.
type Resolution struct {
	Kind        Kind
	Name        string
	Args        string
	RawCommand  string
	Suggestions []string
}

// Router separates local TUI slash commands from ACP agent commands.
type Router struct {
	reg *Registry
}

// NewRouter creates a Router backed by reg.
func NewRouter(reg *Registry) *Router {
	return &Router{reg: reg}
}

// Resolve classifies input. selectedSource may be empty (raw Enter) or set
// from an autocomplete selection (SourceLocal / SourceAgent).
func (r *Router) Resolve(input string, selectedSource Source) Resolution {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return Resolution{Kind: KindPrompt}
	}

	body := strings.TrimPrefix(trimmed, "/")
	if body == "" {
		return Resolution{Kind: KindUnknown, Suggestions: r.closest("", 3)}
	}

	head := body
	args := ""
	if idx := strings.IndexAny(body, " \t\n"); idx >= 0 {
		head = body[:idx]
		args = strings.TrimSpace(body[idx+1:])
	}

	lowerHead := strings.ToLower(head)
	forcedSource := selectedSource
	cmdName := lowerHead
	if strings.HasPrefix(lowerHead, "local:") {
		forcedSource = SourceLocal
		cmdName = strings.TrimPrefix(lowerHead, "local:")
	} else if strings.HasPrefix(lowerHead, "agent:") {
		forcedSource = SourceAgent
		cmdName = strings.TrimPrefix(lowerHead, "agent:")
	}

	if cmdName == "quit" && forcedSource != SourceAgent {
		cmdName = "exit"
	}

	localEntry, okLocal := r.reg.hasLocal(cmdName)
	agentEntry, okAgent := r.reg.hasAgent(cmdName)

	switch forcedSource {
	case SourceLocal:
		if okLocal {
			return Resolution{Kind: KindLocal, Name: localEntry.Name, Args: args}
		}
		return Resolution{Kind: KindUnknown, Name: cmdName, Suggestions: r.closest(cmdName, 3)}
	case SourceAgent:
		if okAgent {
			raw := "/" + agentEntry.Name
			if args != "" {
				raw += " " + args
			}
			return Resolution{Kind: KindAgent, Name: agentEntry.Name, Args: args, RawCommand: raw}
		}
		return Resolution{Kind: KindUnknown, Name: cmdName, Suggestions: r.closest(cmdName, 3)}
	default:
		// Raw input without popup selection: local command wins on collision.
		if okLocal {
			return Resolution{Kind: KindLocal, Name: localEntry.Name, Args: args}
		}
		if okAgent {
			raw := "/" + agentEntry.Name
			if args != "" {
				raw += " " + args
			}
			return Resolution{Kind: KindAgent, Name: agentEntry.Name, Args: args, RawCommand: raw}
		}
		return Resolution{Kind: KindUnknown, Name: cmdName, Suggestions: r.closest(cmdName, 3)}
	}
}

func (r *Router) closest(name string, limit int) []string {
	type cand struct {
		name string
		dist int
	}
	seen := make(map[string]struct{})
	var cands []cand
	for _, e := range r.reg.All() {
		if _, ok := seen[e.Name]; ok {
			continue
		}
		seen[e.Name] = struct{}{}
		d := levenshtein(name, e.Name)
		if name != "" && strings.HasPrefix(e.Name, name) {
			d = 0
		}
		cands = append(cands, cand{name: e.Name, dist: d})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].name < cands[j].name
	})
	var out []string
	for _, c := range cands {
		if name == "" || c.dist <= 3 || strings.Contains(c.name, name) {
			out = append(out, "/"+c.name)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	dp := make([]int, len(rb)+1)
	for j := range dp {
		dp[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		prev := dp[0]
		dp[0] = i
		for j := 1; j <= len(rb); j++ {
			cur := dp[j]
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			dp[j] = min3(dp[j]+1, dp[j-1]+1, prev+cost)
			prev = cur
		}
	}
	return dp[len(rb)]
}

func min3(a, b, c int) int {
	if a <= b && a <= c {
		return a
	}
	if b <= c {
		return b
	}
	return c
}
