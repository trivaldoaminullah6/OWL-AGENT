package tui

import (
	"strings"

	"github.com/charmbracelet/glamour"
)

const maxMarkdownCacheEntries = 64

// MarkdownCache caches glamour-rendered markdown per message ID and width.
// It lazily initializes glamour.TermRenderer on first render and passes an
// explicit style (dark/light/notty) instead of WithAutoStyle() so terminal OSC
// queries never race with Bubble Tea.
type MarkdownCache struct {
	width    int
	styleKey string
	theme    Theme
	renderer *glamour.TermRenderer
	entries  map[int]string
}

func NewMarkdownCache(theme Theme, width int) *MarkdownCache {
	c := &MarkdownCache{
		entries: make(map[int]string),
	}
	c.Configure(theme, width)
	return c
}

func styleNameForTheme(t Theme) string {
	if t.NoColor {
		return "notty"
	}
	if t.IsMono && t.IsLight {
		return "mono-light"
	}
	if t.IsMono {
		return "mono-dark"
	}
	if t.IsLight {
		return "light"
	}
	return "dark"
}

// Configure updates width/style and invalidates cached renders when changed.
// Renderer initialization is deferred until the first markdown render.
func (c *MarkdownCache) Configure(theme Theme, width int) {
	if width < 20 {
		width = 20
	}
	sk := styleNameForTheme(theme)
	if c.width == width && c.styleKey == sk {
		c.theme = theme
		return
	}
	c.width = width
	c.styleKey = sk
	c.theme = theme
	c.renderer = nil
	if len(c.entries) > 0 {
		c.entries = make(map[int]string)
	}
}

func (c *MarkdownCache) ensureRenderer() *glamour.TermRenderer {
	if c.renderer != nil {
		return c.renderer
	}
	if c.width < 20 {
		c.width = 20
	}
	if c.styleKey == "" {
		c.styleKey = styleNameForTheme(c.theme)
	}
	var styleOpt glamour.TermRendererOption
	switch c.styleKey {
	case "mono-dark":
		styleOpt = glamour.WithStylesFromJSONBytes(monoDarkGlamourStyle)
	case "mono-light":
		styleOpt = glamour.WithStylesFromJSONBytes(monoLightGlamourStyle)
	default:
		styleOpt = glamour.WithStandardStyle(c.styleKey)
	}

	r, err := glamour.NewTermRenderer(
		styleOpt,
		glamour.WithWordWrap(c.width),
	)
	if err == nil {
		c.renderer = r
	}
	return c.renderer
}

// Clear drops all cached entries.
func (c *MarkdownCache) Clear() {
	c.entries = make(map[int]string)
}

// Invalidate drops a single message cache entry.
func (c *MarkdownCache) Invalidate(msgID int) {
	delete(c.entries, msgID)
}

// RenderOnce renders markdown without retaining a duplicate copy in MarkdownCache.
func (c *MarkdownCache) RenderOnce(md string) string {
	r := c.ensureRenderer()
	if r == nil {
		return md
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	return normalizeRenderedMarkdown(out)
}

// Render returns cached rendered markdown for msgID, or renders and caches it.
func (c *MarkdownCache) Render(msgID int, md string) string {
	if cached, ok := c.entries[msgID]; ok {
		return cached
	}
	if len(c.entries) >= maxMarkdownCacheEntries {
		c.entries = make(map[int]string)
	}
	rendered := c.RenderOnce(md)
	c.entries[msgID] = rendered
	return rendered
}

func normalizeRenderedMarkdown(out string) string {
	s := strings.Trim(out, "\r\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	allTwoSpaceIndented := true
	hasContent := false
	for i, l := range lines {
		l = strings.TrimRight(l, " \t")
		lines[i] = l
		if l != "" {
			hasContent = true
			if !strings.HasPrefix(l, "  ") {
				allTwoSpaceIndented = false
			}
		}
	}
	if hasContent && allTwoSpaceIndented {
		for i, l := range lines {
			if len(l) >= 2 && strings.HasPrefix(l, "  ") {
				lines[i] = l[2:]
			}
		}
	}

	var outLines []string
	blankRun := 0
	for _, l := range lines {
		if l == "" {
			blankRun++
			if blankRun <= 1 {
				outLines = append(outLines, l)
			}
			continue
		}
		blankRun = 0
		outLines = append(outLines, l)
	}
	return strings.Trim(strings.Join(outLines, "\n"), "\n")
}

var monoDarkGlamourStyle = []byte(`{
  "document": {
    "color": "#E5E5E5",
    "margin": 0
  },
  "block_quote": {
    "color": "#A3A3A3",
    "indent": 1,
    "indent_token": "│ "
  },
  "paragraph": {},
  "list": {
    "level_indent": 2
  },
  "heading": {
    "block_suffix": "\n",
    "color": "#FFFFFF",
    "bold": true
  },
  "h1": {
    "prefix": "# ",
    "color": "#FFFFFF",
    "bold": true
  },
  "h2": {
    "prefix": "## ",
    "color": "#FFFFFF",
    "bold": true
  },
  "h3": {
    "prefix": "### ",
    "color": "#E5E5E5",
    "bold": true
  },
  "h4": {
    "prefix": "#### ",
    "color": "#D4D4D4",
    "bold": true
  },
  "h5": {
    "prefix": "##### ",
    "color": "#A3A3A3",
    "bold": true
  },
  "h6": {
    "prefix": "###### ",
    "color": "#A3A3A3"
  },
  "text": {},
  "strikethrough": {
    "crossed_out": true
  },
  "emph": {
    "italic": true
  },
  "strong": {
    "color": "#FFFFFF",
    "bold": true
  },
  "hr": {
    "color": "#525252",
    "format": "\n────────\n"
  },
  "item": {
    "block_prefix": "• "
  },
  "enumeration": {
    "block_prefix": ". "
  },
  "task": {
    "ticked": "[✓] ",
    "unticked": "[ ] "
  },
  "link": {
    "color": "#FFFFFF",
    "underline": true
  },
  "link_text": {
    "color": "#FFFFFF",
    "bold": true
  },
  "image": {
    "color": "#A3A3A3",
    "underline": true
  },
  "image_text": {
    "color": "#A3A3A3",
    "format": "Image: {{.text}} →"
  },
  "code": {
    "prefix": " ",
    "suffix": " ",
    "color": "#FFFFFF",
    "background_color": "#262626"
  },
  "code_block": {
    "color": "#D4D4D4",
    "margin": 1,
    "chroma": {
      "text": { "color": "#E5E5E5" },
      "error": { "color": "#FFFFFF", "bold": true },
      "comment": { "color": "#737373", "italic": true },
      "comment_preproc": { "color": "#A3A3A3" },
      "keyword": { "color": "#FFFFFF", "bold": true },
      "keyword_reserved": { "color": "#FFFFFF", "bold": true },
      "keyword_namespace": { "color": "#D4D4D4", "bold": true },
      "keyword_type": { "color": "#D4D4D4" },
      "operator": { "color": "#A3A3A3" },
      "punctuation": { "color": "#A3A3A3" },
      "name": { "color": "#E5E5E5" },
      "name_builtin": { "color": "#FFFFFF" },
      "name_tag": { "color": "#FFFFFF", "bold": true },
      "name_attribute": { "color": "#D4D4D4" },
      "name_class": { "color": "#FFFFFF", "bold": true },
      "name_constant": { "color": "#D4D4D4" },
      "name_decorator": { "color": "#A3A3A3" },
      "name_exception": { "color": "#FFFFFF", "bold": true },
      "name_function": { "color": "#FFFFFF" },
      "name_other": { "color": "#E5E5E5" },
      "literal": { "color": "#D4D4D4" },
      "literal_number": { "color": "#D4D4D4" },
      "literal_date": { "color": "#D4D4D4" },
      "literal_string": { "color": "#A3A3A3" },
      "literal_string_escape": { "color": "#FFFFFF" },
      "generic_deleted": { "color": "#F87171" },
      "generic_emph": { "italic": true },
      "generic_inserted": { "color": "#4ADE80" },
      "generic_strong": { "bold": true },
      "generic_subheading": { "color": "#A3A3A3" },
      "background": { "background_color": "#1A1A1A" }
    }
  },
  "table": {
    "center_separator": "┼",
    "column_separator": "│",
    "row_separator": "─"
  },
  "definition_list": {},
  "definition_term": {},
  "definition_description": {
    "block_prefix": "\n🠶 "
  },
  "html_block": {},
  "html_span": {}
}`)

var monoLightGlamourStyle = []byte(`{
  "document": {
    "color": "#171717",
    "margin": 0
  },
  "block_quote": {
    "color": "#525252",
    "indent": 1,
    "indent_token": "│ "
  },
  "paragraph": {},
  "list": {
    "level_indent": 2
  },
  "heading": {
    "block_suffix": "\n",
    "color": "#000000",
    "bold": true
  },
  "h1": {
    "prefix": "# ",
    "color": "#000000",
    "bold": true
  },
  "h2": {
    "prefix": "## ",
    "color": "#000000",
    "bold": true
  },
  "h3": {
    "prefix": "### ",
    "color": "#171717",
    "bold": true
  },
  "h4": {
    "prefix": "#### ",
    "color": "#404040",
    "bold": true
  },
  "h5": {
    "prefix": "##### ",
    "color": "#525252",
    "bold": true
  },
  "h6": {
    "prefix": "###### ",
    "color": "#525252"
  },
  "text": {},
  "strikethrough": {
    "crossed_out": true
  },
  "emph": {
    "italic": true
  },
  "strong": {
    "color": "#000000",
    "bold": true
  },
  "hr": {
    "color": "#737373",
    "format": "\n────────\n"
  },
  "item": {
    "block_prefix": "• "
  },
  "enumeration": {
    "block_prefix": ". "
  },
  "task": {
    "ticked": "[✓] ",
    "unticked": "[ ] "
  },
  "link": {
    "color": "#000000",
    "underline": true
  },
  "link_text": {
    "color": "#000000",
    "bold": true
  },
  "image": {
    "color": "#525252",
    "underline": true
  },
  "image_text": {
    "color": "#525252",
    "format": "Image: {{.text}} →"
  },
  "code": {
    "prefix": " ",
    "suffix": " ",
    "color": "#000000",
    "background_color": "#EAEAEA"
  },
  "code_block": {
    "color": "#171717",
    "margin": 1,
    "chroma": {
      "text": { "color": "#171717" },
      "error": { "color": "#000000", "bold": true },
      "comment": { "color": "#737373", "italic": true },
      "comment_preproc": { "color": "#525252" },
      "keyword": { "color": "#000000", "bold": true },
      "keyword_reserved": { "color": "#000000", "bold": true },
      "keyword_namespace": { "color": "#404040", "bold": true },
      "keyword_type": { "color": "#404040" },
      "operator": { "color": "#525252" },
      "punctuation": { "color": "#525252" },
      "name": { "color": "#171717" },
      "name_builtin": { "color": "#000000" },
      "name_tag": { "color": "#000000", "bold": true },
      "name_attribute": { "color": "#404040" },
      "name_class": { "color": "#000000", "bold": true },
      "name_constant": { "color": "#404040" },
      "name_decorator": { "color": "#525252" },
      "name_exception": { "color": "#000000", "bold": true },
      "name_function": { "color": "#000000" },
      "name_other": { "color": "#171717" },
      "literal": { "color": "#404040" },
      "literal_number": { "color": "#404040" },
      "literal_date": { "color": "#404040" },
      "literal_string": { "color": "#525252" },
      "literal_string_escape": { "color": "#000000" },
      "generic_deleted": { "color": "#B91C1C" },
      "generic_emph": { "italic": true },
      "generic_inserted": { "color": "#15803D" },
      "generic_strong": { "bold": true },
      "generic_subheading": { "color": "#525252" },
      "background": { "background_color": "#F5F5F5" }
    }
  },
  "table": {
    "center_separator": "┼",
    "column_separator": "│",
    "row_separator": "─"
  },
  "definition_list": {},
  "definition_term": {},
  "definition_description": {
    "block_prefix": "\n🠶 "
  },
  "html_block": {},
  "html_span": {}
}`)
