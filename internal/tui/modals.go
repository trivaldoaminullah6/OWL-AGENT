package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"owl-agent/internal/backend"
	"owl-agent/internal/commands"
	"owl-agent/internal/detect"
	"owl-agent/internal/knowledge"
	"owl-agent/internal/memory"
	"owl-agent/internal/ninerouter"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalPermission
	modalPlan
	modalAutoConfirm
	modalAITool
	modalUsage
	modalModel
	modalResume
	modalTheme
	modalHelp
	modalAllMD
	modalMemory
	modalNineRouter
)

const (
	allMDSubList = iota
	allMDSubImport
	allMDSubConfirmDelete
)

const (
	memSubMain = iota
	memSubPreview
	memSubPinInput
)

type modelChoiceItem struct {
	ConfigID string
	Label    string
	Value    string
	Active   bool
}

type ModalState struct {
	Kind             modalKind
	SelIdx           int
	Loading          bool
	ErrText          string
	PermQueue        []backend.PermissionRequest
	PlanQueue        []backend.PlanProposal
	Usage            *backend.Usage
	UsageUnsupported bool
	ModelItems       []modelChoiceItem
	ModelReadOnly    bool
	ActiveModelLabel string
	Sessions         []backend.SessionInfo
	ToolStatuses     []detect.ToolStatus
	ActiveToolID     string
	Themes           []string
	HelpItems        []commands.Entry
	AllMDBundle      knowledge.Bundle
	AllMDMode        string
	AllMDSelected    map[string]bool
	AllMDTargetDir   string
	AllMDSubMode     int
	AllMDImportInput string
	AllMDDeleteIdx   int
	AllMDNotice      string
	MemorySubMode    int
	MemoryStats      memory.StoreStats
	MemoryPreview    string
	MemoryPinInput   string
	MemoryNotice     string
	NineRouter       ninerouter.Snapshot
	NineRouterNotice string
}

func (m *ModalState) Active() bool {
	return m.Kind != modalNone
}

func (m *ModalState) EnqueuePermission(ev backend.PermissionRequest) {
	m.PermQueue = append(m.PermQueue, ev)
	if m.Kind != modalPermission && m.Kind != modalPlan {
		m.Kind = modalPermission
		m.SelIdx = 0
		m.ErrText = ""
	}
}

func (m *ModalState) CurrentPermission() (backend.PermissionRequest, bool) {
	if len(m.PermQueue) == 0 {
		return backend.PermissionRequest{}, false
	}
	return m.PermQueue[0], true
}

func (m *ModalState) PopPermission() {
	if len(m.PermQueue) > 0 {
		m.PermQueue = m.PermQueue[1:]
	}
	m.SelIdx = 0
	m.advancePendingModal()
}

func (m *ModalState) ClearPermissions() {
	m.PermQueue = nil
	if m.Kind == modalPermission {
		m.advancePendingModal()
	}
}

func (m *ModalState) EnqueuePlan(ev backend.PlanProposal) {
	if len(ev.Options) == 0 {
		ev.Options = []backend.PermissionOption{
			{ID: "approve", Label: "Approve & execute plan", Kind: "allow_once"},
			{ID: "reject", Label: "Reject plan", Kind: "reject_once"},
		}
	}
	m.PlanQueue = append(m.PlanQueue, ev)
	if m.Kind != modalPermission && m.Kind != modalPlan {
		m.Kind = modalPlan
		m.SelIdx = 0
		m.ErrText = ""
	}
}

func (m *ModalState) CurrentPlan() (backend.PlanProposal, bool) {
	if len(m.PlanQueue) == 0 {
		return backend.PlanProposal{}, false
	}
	return m.PlanQueue[0], true
}

func (m *ModalState) PopPlan() {
	if len(m.PlanQueue) > 0 {
		m.PlanQueue = m.PlanQueue[1:]
	}
	m.SelIdx = 0
	m.advancePendingModal()
}

func (m *ModalState) ClearPlans() {
	m.PlanQueue = nil
	if m.Kind == modalPlan {
		m.advancePendingModal()
	}
}

func (m *ModalState) advancePendingModal() {
	switch {
	case len(m.PermQueue) > 0:
		m.Kind = modalPermission
	case len(m.PlanQueue) > 0:
		m.Kind = modalPlan
	default:
		m.Kind = modalNone
	}
}

func (m *ModalState) HasBlockingRequest() bool {
	return len(m.PermQueue) > 0 || len(m.PlanQueue) > 0
}

func (m *ModalState) Close() {
	if m.Kind == modalPermission || m.Kind == modalPlan {
		return
	}
	m.Kind = modalNone
	m.SelIdx = 0
	m.ErrText = ""
	m.Loading = false
	m.UsageUnsupported = false
	m.ModelReadOnly = false
	m.NineRouterNotice = ""
}

func (m *ModalState) ListLen() int {
	switch m.Kind {
	case modalPermission:
		if p, ok := m.CurrentPermission(); ok {
			return len(p.Options)
		}
	case modalPlan:
		if p, ok := m.CurrentPlan(); ok {
			return len(p.Options)
		}
	case modalAutoConfirm:
		return 2
	case modalAITool:
		return len(m.ToolStatuses)
	case modalModel:
		return len(m.ModelItems)
	case modalResume:
		return len(m.Sessions)
	case modalTheme:
		return len(m.Themes)
	case modalAllMD:
		if m.AllMDSubMode == allMDSubList {
			return 1 + len(m.AllMDBundle.Docs)
		}
		return 0
	case modalNineRouter:
		if m.NineRouter.Status == ninerouter.StatusActive {
			return 1 + len(m.NineRouter.MenuItems())
		}
		return 1
	}
	return 0
}

func (m *ModalState) Move(delta int) {
	n := m.ListLen()
	if n <= 0 {
		return
	}
	m.SelIdx = (m.SelIdx + delta + n) % n
}

func (m *ModalState) View(t Theme, width, height int) string {
	boxW := width - 6
	padH, padV := 2, 1
	if width < 36 {
		boxW = width - 4
		padH = 1
	}
	if height > 0 && height < 18 {
		padV = 0
	}
	if boxW > 88 {
		boxW = 88
	}
	if boxW < 14 {
		boxW = 14
	}
	innerW := boxW - (padH * 2)
	if innerW < 10 {
		innerW = 10
	}

	var body string
	switch m.Kind {
	case modalPermission:
		body = m.viewPermission(t, innerW)
	case modalPlan:
		body = m.viewPlan(t, innerW)
	case modalAutoConfirm:
		body = m.viewAutoConfirm(t, innerW)
	case modalAITool:
		body = m.viewAITool(t, innerW)
	case modalUsage:
		body = m.viewUsage(t, innerW)
	case modalModel:
		body = m.viewModel(t, innerW)
	case modalResume:
		body = m.viewResume(t, innerW)
	case modalTheme:
		body = m.viewTheme(t, innerW)
	case modalHelp:
		body = m.viewHelp(t, innerW)
	case modalAllMD:
		body = m.viewAllMD(t, innerW)
	case modalMemory:
		body = m.viewMemory(t, innerW)
	case modalNineRouter:
		body = m.viewNineRouter(t, innerW)
	}
	if height > 0 {
		maxBodyH := height - 2 - (padV * 2) - 2
		if maxBodyH < 3 {
			maxBodyH = 3
		}
		body = clampModalBody(body, maxBodyH)
	}
	boxStyle := t.ModalBox.Padding(padV, padH).Width(boxW)
	return boxStyle.Render(body)
}

func clampModalBody(body string, maxLines int) string {
	lines := strings.Split(body, "\n")
	if maxLines <= 0 || len(lines) <= maxLines {
		return body
	}
	if maxLines <= 3 {
		return strings.Join(lines[:maxLines], "\n")
	}
	// Keep title (lines[0]) and footer hint (lines[len-1]); window middle around active selection.
	head := lines[0]
	foot := lines[len(lines)-1]
	mid := lines[1 : len(lines)-1]
	quota := maxLines - 2
	if len(mid) <= quota {
		return body
	}
	focus := -1
	for i, l := range mid {
		if strings.Contains(l, "\x1b[7m") {
			focus = i
			break
		}
	}
	start := 0
	if focus >= 0 {
		start = focus - quota/2
	}
	if start+quota > len(mid) {
		start = len(mid) - quota
	}
	if start < 0 {
		start = 0
	}
	end := start + quota
	if end > len(mid) {
		end = len(mid)
	}
	out := make([]string, 0, maxLines)
	out = append(out, head)
	out = append(out, mid[start:end]...)
	out = append(out, foot)
	return strings.Join(out, "\n")
}

func (m *ModalState) viewPermission(t Theme, w int) string {
	p, ok := m.CurrentPermission()
	if !ok {
		return ""
	}
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Warning).Render("Permission Required"))
	if len(m.PermQueue) > 1 {
		b.WriteString(fmt.Sprintf(" (+%d queued)", len(m.PermQueue)-1))
	}
	b.WriteString("\n\n")
	b.WriteString(fmt.Sprintf("Tool: %s (%s)\n", p.ToolName, p.Kind))
	if p.Title != "" {
		b.WriteString(fmt.Sprintf("Action: %s\n", truncateStr(p.Title, w)))
	}
	if p.Args != "" {
		b.WriteString("\n" + truncateThought(p.Args, 350) + "\n")
	}
	b.WriteByte('\n')
	for i, opt := range p.Options {
		line := truncateStr(fmt.Sprintf("[%d] %s (%s)", i+1, opt.Label, opt.Kind), w)
		if i == m.SelIdx {
			b.WriteString(t.PopupSel.Width(w).Render(line))
		} else {
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter pilih │ 1-9 shortcut │ Esc/Ctrl+C batal", w)))
	return b.String()
}

func (m *ModalState) viewPlan(t Theme, w int) string {
	p, ok := m.CurrentPlan()
	if !ok {
		return ""
	}
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Plan Proposal"))
	b.WriteString("\n\n")
	if p.Title != "" {
		b.WriteString(t.ProcessLabel.Render(truncateStr(p.Title, w)) + "\n\n")
	}
	if p.Plan != "" {
		b.WriteString(truncateThought(p.Plan, 700) + "\n\n")
	}
	for i, opt := range p.Options {
		line := truncateStr(fmt.Sprintf("[%d] %s", i+1, opt.Label), w)
		if i == m.SelIdx {
			b.WriteString(t.PopupSel.Width(w).Render(line))
		} else {
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter pilih │ y setuju │ n tolak │ Esc/Ctrl+C batal", w)))
	return b.String()
}

func (m *ModalState) viewAutoConfirm(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Warning).Render("Konfirmasi Mode Auto"))
	b.WriteString("\n\n")
	b.WriteString("Mode auto menyetujui edit file dan perintah aman secara otomatis.\n")
	b.WriteString("Konfirmasi ini hanya diminta sekali untuk sesi ini.\n\n")

	opts := []string{
		"[1] Lanjutkan dengan mode auto",
		"[2] Batal, kembali ke mode default",
	}
	for i, line := range opts {
		line = truncateStr(line, w)
		if i == m.SelIdx {
			b.WriteString(t.PopupSel.Width(w).Render(line))
		} else {
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter pilih │ y lanjut │ n/Esc batal", w)))
	return b.String()
}

func (m *ModalState) viewAITool(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("AI Tool"))
	b.WriteString("\n\n")

	if len(m.ToolStatuses) == 0 {
		b.WriteString("Belum ada data status tool.\n")
	} else {
		for i, st := range m.ToolStatuses {
			mark := "  "
			if st.ID == m.ActiveToolID {
				mark = "* "
			}
			var badge, detail string
			switch st.Status {
			case detect.StatusReady:
				ver := st.Version
				if ver != "" && !strings.HasPrefix(strings.ToLower(ver), "v") {
					ver = "v" + ver
				}
				badge = "✓ ready"
				detail = ver
			case detect.StatusChecking:
				badge = "… checking..."
			case detect.StatusTimeout:
				badge = "⏱ timeout"
				detail = st.Message
			case detect.StatusUnauthenticated:
				badge = "! belum login"
				detail = st.Message
			default:
				badge = "✗ belum terpasang"
				detail = st.Message
			}
			var line string
			if w < 44 {
				line = truncateStr(fmt.Sprintf("%s%s %s %s", mark, st.Name, badge, detail), w)
			} else {
				line = truncateStr(fmt.Sprintf("%s%-17s %-18s %s", mark, st.Name, badge, detail), w)
			}
			if i == m.SelIdx {
				b.WriteString(t.PopupSel.Width(w).Render(line))
			} else if st.Status == detect.StatusReady {
				b.WriteString(line)
			} else {
				b.WriteString(t.DimText.Render(line))
			}
			b.WriteByte('\n')

			if st.Status == detect.StatusMissing && st.InstallHint != "" {
				b.WriteString("    " + t.DimText.Render(truncateStr("→ "+st.InstallHint, maxInt(6, w-4))) + "\n")
			} else if st.Status == detect.StatusUnauthenticated && st.AuthHint != "" {
				b.WriteString("    " + t.DimText.Render(truncateStr("→ "+st.AuthHint, maxInt(6, w-4))) + "\n")
			} else if st.Status == detect.StatusTimeout && st.Selectable() {
				b.WriteString("    " + t.DimText.Render(truncateStr("→ Tekan Enter untuk tetap mencoba, atau r untuk refresh", maxInt(6, w-4))) + "\n")
			}
		}
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("Enter pilih · r refresh · Esc tutup", w)))
	return b.String()
}

func (m *ModalState) viewUsage(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Account Quota Usage"))
	b.WriteString("\n\n")
	if m.Loading {
		b.WriteString("Memuat data quota...\n\n")
		b.WriteString(t.DimText.Render("Esc tutup"))
		return b.String()
	}
	if m.UsageUnsupported {
		b.WriteString("Usage tidak tersedia untuk tool aktif (tidak disediakan CLI).\n\n")
		b.WriteString(t.DimText.Render("Tekan Esc / Enter untuk tutup"))
		return b.String()
	}
	if m.ErrText != "" {
		b.WriteString("Error: " + m.ErrText + "\n\n")
		b.WriteString(t.DimText.Render("r coba lagi │ Esc / Enter tutup"))
		return b.String()
	}
	if m.Usage != nil {
		if m.Usage.Source != "" {
			ts := ""
			if !m.Usage.FetchedAt.IsZero() {
				ts = " · diambil " + m.Usage.FetchedAt.Format("15:04")
			}
			b.WriteString(t.DimText.Render("Sumber: "+m.Usage.Source+ts) + "\n\n")
		}
		lastGroup := ""
		barW := 20
		nameW := 22
		if w < 58 {
			barW = 10
			nameW = maxInt(8, w-28)
		}
		for _, it := range m.Usage.Items {
			if it.Group != "" && it.Group != lastGroup {
				if lastGroup != "" {
					b.WriteByte('\n')
				}
				b.WriteString(lipgloss.NewStyle().Bold(true).Render(truncateStr(it.Group, w)) + "\n")
				lastGroup = it.Group
			}
			pctText := "n/a"
			bar := renderBar(0, barW)
			if it.RemainingFraction != nil {
				pct := int(*it.RemainingFraction*100 + 0.5)
				bar = renderBar(pct, barW)
				pctText = fmt.Sprintf("%3d%%", pct)
			} else if it.Used != nil && it.Max != nil && *it.Max > 0 {
				rem := 100 - int((*it.Used / *it.Max)*100+0.5)
				bar = renderBar(rem, barW)
				pctText = fmt.Sprintf("%3d%%", rem)
			} else {
				bar = "[" + strings.Repeat("?", barW) + "]"
			}
			resetInfo := "(Full)"
			if it.ResetAt != nil {
				resetInfo = formatResetTimePtr(it.ResetAt)
			}
			var line string
			if w < 38 {
				line = truncateStr(fmt.Sprintf("  %s %s %s", it.Name, pctText, resetInfo), w)
			} else {
				line = truncateStr(fmt.Sprintf("  %-*s %s %s  %s", nameW, truncateStr(it.Name, nameW), bar, pctText, resetInfo), w)
			}
			b.WriteString(line + "\n")
		}
		b.WriteByte('\n')
	}
	b.WriteString(t.DimText.Render(truncateStr("r refresh │ Esc / Enter tutup", w)))
	return b.String()
}

func (m *ModalState) viewModel(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Model, Thinking & Mode"))
	b.WriteString("\n\n")
	if m.Loading {
		b.WriteString("Memuat konfigurasi...\n")
	} else if m.ErrText != "" {
		b.WriteString("Error: " + m.ErrText + "\n")
	} else if m.ModelReadOnly {
		lbl := m.ActiveModelLabel
		if lbl == "" {
			lbl = "(tidak dilaporkan)"
		}
		b.WriteString("Model aktif: " + lbl + "\n\n")
		b.WriteString(t.DimText.Render("Ganti model tidak didukung oleh tool aktif.") + "\n")
	} else if len(m.ModelItems) == 0 {
		b.WriteString("Tidak ada opsi tersedia.\n")
	} else {
		maxShow := 14
		start := 0
		if m.SelIdx >= maxShow {
			start = m.SelIdx - maxShow + 1
		}
		end := start + maxShow
		if end > len(m.ModelItems) {
			end = len(m.ModelItems)
		}
		for i := start; i < end; i++ {
			it := m.ModelItems[i]
			mark := "  "
			if it.Active {
				mark = "* "
			}
			line := truncateStr(mark+it.Label, w)
			if i == m.SelIdx {
				b.WriteString(t.PopupSel.Width(w).Render(line))
			} else {
				b.WriteString(line)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter terapkan │ Esc tutup", w)))
	return b.String()
}

func (m *ModalState) viewResume(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Resume Session"))
	b.WriteString("\n\n")
	if m.Loading {
		b.WriteString("Mengambil daftar sesi...\n")
	} else if m.ErrText != "" {
		b.WriteString("Error: " + m.ErrText + "\n")
	} else if len(m.Sessions) == 0 {
		b.WriteString("Belum ada sesi tersimpan.\n")
	} else {
		maxShow := 12
		if len(m.Sessions) < maxShow {
			maxShow = len(m.Sessions)
		}
		for i := 0; i < maxShow; i++ {
			s := m.Sessions[i]
			title := s.Title
			if title == "" {
				title = string(s.ID)
			}
			toolTag := ""
			if s.ToolID != "" {
				toolTag = "[" + s.ToolID + "] "
			}
			titleW := 30
			if w < 46 {
				titleW = maxInt(8, w-12)
			}
			cwdW := maxInt(0, w-titleW-12)
			var line string
			if cwdW < 6 {
				line = truncateStr(fmt.Sprintf("%s%s", toolTag, title), w)
			} else {
				line = truncateStr(fmt.Sprintf("%s%-*s  %s", toolTag, titleW, truncateStr(title, titleW), truncateStr(s.CWD, cwdW)), w)
			}
			if i == m.SelIdx {
				b.WriteString(t.PopupSel.Width(w).Render(line))
			} else {
				b.WriteString(line)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter muat sesi │ Esc tutup", w)))
	return b.String()
}

func (m *ModalState) viewTheme(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Select Theme"))
	b.WriteString("\n\n")
	for i, name := range m.Themes {
		mark := "  "
		if name == t.Name {
			mark = "* "
		}
		line := truncateStr(mark+name, w)
		if i == m.SelIdx {
			b.WriteString(t.PopupSel.Width(w).Render(line))
		} else {
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ + Enter simpan │ Esc tutup", w)))
	return b.String()
}

func (m *ModalState) viewHelp(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render(truncateStr("OWL-AGENT Commands & Shortcuts", w)))
	b.WriteString("\n\n")
	for _, e := range m.HelpItems {
		var line string
		if w < 44 {
			line = truncateStr(fmt.Sprintf("  /%s %s", e.Name, e.Description), w)
		} else {
			line = truncateStr(fmt.Sprintf("  /%-14s [%-5s] %s", e.Name, e.SourceBadge(), e.Description), w)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" + t.ProcessLabel.Render("Shortcuts:") + "\n")
	for _, sc := range []string{
		"  Shift+Tab    Ganti mode (default/edit/plan/auto)",
		"  @file        Tag file/folder ke prompt",
		"  Ctrl+V       Paste gambar / teks dari clipboard",
		"  Ctrl+X       Hapus lampiran gambar",
		"  Ctrl+Y       Salin jawaban terakhir (/copy)",
		"  Wheel/PgUp   Scroll riwayat chat",
	} {
		b.WriteString(truncateStr(sc, w) + "\n")
	}
	b.WriteString("\n" + t.DimText.Render(truncateStr("Tip: /local:<cmd> atau /agent:<cmd> saat bentrok. Esc tutup.", w)))
	return b.String()
}

func (m *ModalState) viewAllMD(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("AI Knowledge & Skills (/all-md)"))
	b.WriteString("\n\n")

	total := len(m.AllMDBundle.Docs)
	activeCount := 0
	switch knowledge.NormalizeMode(m.AllMDMode) {
	case knowledge.ModeAll:
		activeCount = total
	case knowledge.ModeSelected:
		for _, d := range m.AllMDBundle.Docs {
			if m.AllMDSelected[d.RelPath] || m.AllMDSelected[d.Name] {
				activeCount++
			}
		}
	}

	var modeLine string
	switch knowledge.NormalizeMode(m.AllMDMode) {
	case knowledge.ModeOff:
		modeLine = fmt.Sprintf("Mode: Nonaktif (0/%d aktif · agy & claude)", total)
	case knowledge.ModeSelected:
		modeLine = fmt.Sprintf("Mode: Pilih Manual (%d/%d aktif · agy & claude)", activeCount, total)
	default:
		modeLine = fmt.Sprintf("Mode: All Aktif (%d/%d aktif · agy & claude)", activeCount, total)
	}
	b.WriteString(modeLine + "\n")

	target := m.AllMDTargetDir
	if target == "" {
		target = "all-md"
	}
	b.WriteString(t.DimText.Render("Folder: "+truncateStr(shortenHome(target), maxInt(16, w-10))) + "\n")

	if m.AllMDNotice != "" {
		b.WriteString("\n" + lipgloss.NewStyle().Foreground(t.Warning).Render("• "+truncateStr(m.AllMDNotice, w-4)) + "\n")
	}
	b.WriteByte('\n')

	switch m.AllMDSubMode {
	case allMDSubImport:
		b.WriteString(t.ProcessLabel.Render("Import file .md ke: ") + truncateStr(shortenHome(target), maxInt(16, w-24)) + "\n\n")
		b.WriteString(fmt.Sprintf("Path: ❯ %s▍\n", m.AllMDImportInput))
		b.WriteString("\n" + t.DimText.Render("Ketik/paste path file .md · Ctrl+V paste · Enter import · Esc batal"))
		return b.String()

	case allMDSubConfirmDelete:
		if m.AllMDDeleteIdx >= 0 && m.AllMDDeleteIdx < len(m.AllMDBundle.Docs) {
			doc := m.AllMDBundle.Docs[m.AllMDDeleteIdx]
			b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Danger).Render(fmt.Sprintf("Hapus %q?", doc.RelPath)) + "\n\n")
			b.WriteString("File: " + truncateStr(shortenHome(doc.FullPath), maxInt(16, w-8)) + "\n")
			b.WriteString("File akan dihapus permanen dari disk.\n")
		}
		b.WriteString("\n" + t.DimText.Render("y / Enter hapus · n / Esc batal"))
		return b.String()
	}

	// Row 0: All Aktif option
	allCheck := "[ ]"
	if knowledge.NormalizeMode(m.AllMDMode) == knowledge.ModeAll {
		allCheck = "[●]"
	}
	allRow := fmt.Sprintf("%s All Aktif — aktifkan semua skill .md (%d file)", allCheck, total)
	if m.SelIdx == 0 {
		b.WriteString(t.PopupSel.Width(w).Render(truncateStr(allRow, w)))
	} else {
		b.WriteString(truncateStr(allRow, w))
	}
	b.WriteByte('\n')

	if total == 0 {
		b.WriteString("\n" + t.DimText.Render("Belum ada file .md. Tekan i untuk import file .md.") + "\n")
	} else {
		maxShow := 10
		start := 0
		fileSel := m.SelIdx - 1
		if fileSel >= maxShow {
			start = fileSel - maxShow + 1
		}
		end := start + maxShow
		if end > total {
			end = total
		}
		for i := start; i < end; i++ {
			d := m.AllMDBundle.Docs[i]
			mark := "[ ]"
			switch knowledge.NormalizeMode(m.AllMDMode) {
			case knowledge.ModeAll:
				mark = "[✓]"
			case knowledge.ModeSelected:
				if m.AllMDSelected[d.RelPath] || m.AllMDSelected[d.Name] {
					mark = "[✓]"
				}
			}
			line := fmt.Sprintf("%s %s — %s (%s)", mark, d.RelPath, d.Title, FormatByteSize(d.Bytes))
			line = truncateStr(line, w)
			if m.SelIdx == i+1 {
				b.WriteString(t.PopupSel.Width(w).Render(line))
			} else {
				b.WriteString(line)
			}
			b.WriteByte('\n')
		}
		if total > end || start > 0 {
			b.WriteString(t.DimText.Render(fmt.Sprintf("  (%d-%d dari %d file)", start+1, end, total)) + "\n")
		}
	}

	if len(m.AllMDBundle.Warnings) > 0 {
		b.WriteString("\n" + lipgloss.NewStyle().Foreground(t.Warning).Render("Peringatan:") + "\n")
		for _, warn := range m.AllMDBundle.Warnings {
			b.WriteString("  ! " + truncateStr(warn, w-4) + "\n")
		}
	}

	b.WriteString("\n" + t.DimText.Render("↑/↓ + Enter pilih · Space toggle · i import · d hapus · t on/off · r reload · Esc tutup"))
	return b.String()
}

func (m *ModalState) viewMemory(t Theme, w int) string {
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render("Cross-Tool Switch Memory (/memory)"))
	b.WriteString("\n\n")

	st := m.MemoryStats
	status := "aktif"
	if !st.Enabled {
		status = "nonaktif"
	}
	src := st.WorkspaceSource
	if src == "" {
		src = "event"
	}
	headerInfo := fmt.Sprintf("Status: %s · Workspace: %s · Turn: %d", status, src, st.TotalTurns)
	if st.NextPayloadSize > 0 {
		approxTok := (st.NextPayloadSize + 3) / 4
		headerInfo += fmt.Sprintf(" · Next: %s (~%s / ~%d tok)", st.NextMode, FormatByteSize(st.NextPayloadSize), approxTok)
	}
	b.WriteString(truncateStr(headerInfo, w) + "\n")

	if m.MemoryNotice != "" {
		b.WriteString("\n" + lipgloss.NewStyle().Foreground(t.Warning).Render("• "+truncateStr(m.MemoryNotice, w-4)) + "\n")
	}
	b.WriteByte('\n')

	switch m.MemorySubMode {
	case memSubPreview:
		b.WriteString(t.ProcessLabel.Render("Preview Handoff Payload:") + "\n\n")
		pv := strings.TrimSpace(m.MemoryPreview)
		if pv == "" {
			b.WriteString(t.DimText.Render("(kosong — belum ada delta/konteks untuk dikirim)") + "\n")
		} else {
			lines := strings.Split(pv, "\n")
			maxShow := 16
			if len(lines) > maxShow {
				lines = append(lines[:maxShow], fmt.Sprintf("... (+%d baris lagi)", len(lines)-maxShow))
			}
			for _, l := range lines {
				b.WriteString(truncateStr(l, w) + "\n")
			}
		}
		b.WriteString("\n" + t.DimText.Render("v / Esc kembali"))
		return b.String()

	case memSubPinInput:
		b.WriteString(t.ProcessLabel.Render("Pin Catatan Penting (maks 5):") + "\n\n")
		b.WriteString(fmt.Sprintf("Catatan: ❯ %s▍\n", m.MemoryPinInput))
		b.WriteString("\n" + t.DimText.Render("Enter simpan · Ctrl+V paste · Esc batal"))
		return b.String()
	}

	if len(st.ToolLags) > 0 {
		b.WriteString(t.ProcessLabel.Render("Status per Tool:") + "\n")
		for _, tl := range st.ToolLags {
			state := "up-to-date"
			if !tl.UpToDate {
				state = fmt.Sprintf("tertinggal %d turn", tl.TurnsLag)
			}
			b.WriteString("  • " + truncateStr(fmt.Sprintf("%s: %s", tl.ToolID, state), w-6) + "\n")
		}
		b.WriteByte('\n')
	}

	if st.Goal != "" {
		b.WriteString(t.ProcessLabel.Render("Tujuan Aktif: ") + truncateStr(st.Goal, maxInt(16, w-15)) + "\n")
	}
	if len(st.Pinned) > 0 {
		b.WriteString(t.ProcessLabel.Render(fmt.Sprintf("Pin (%d):", len(st.Pinned))) + "\n")
		for i, p := range st.Pinned {
			b.WriteString(fmt.Sprintf("  %d. %s\n", i+1, truncateStr(p, w-6)))
		}
	}
	if len(st.Plan) > 0 {
		b.WriteString(t.ProcessLabel.Render(fmt.Sprintf("Rencana (%d):", len(st.Plan))) + "\n")
		maxP := 5
		if len(st.Plan) < maxP {
			maxP = len(st.Plan)
		}
		for i := 0; i < maxP; i++ {
			it := st.Plan[i]
			box := "[ ]"
			if it.Status == "done" {
				box = "[x]"
			} else if it.Status == "in_progress" {
				box = "[~]"
			}
			b.WriteString("  " + box + " " + truncateStr(it.Text, w-8) + "\n")
		}
	}
	if len(st.Delta.Stat) > 0 || len(st.Delta.NewFiles) > 0 {
		b.WriteString(t.ProcessLabel.Render(fmt.Sprintf("Perubahan Workspace (%d file):", len(st.Delta.Stat)+len(st.Delta.NewFiles))) + "\n")
		shown := 0
		for _, fs := range st.Delta.Stat {
			if shown >= 4 {
				break
			}
			b.WriteString(fmt.Sprintf("  • %s +%d/-%d\n", truncateStr(fs.Path, w-18), fs.Added, fs.Removed))
			shown++
		}
		for _, nf := range st.Delta.NewFiles {
			if shown >= 4 {
				break
			}
			b.WriteString("  • baru: " + truncateStr(nf, w-12) + "\n")
			shown++
		}
	}
	if len(st.RecentTurns) > 0 {
		b.WriteString(t.ProcessLabel.Render(fmt.Sprintf("Turn Terakhir (%d):", len(st.RecentTurns))) + "\n")
		start := len(st.RecentTurns) - 3
		if start < 0 {
			start = 0
		}
		for _, td := range st.RecentTurns[start:] {
			b.WriteString("  " + truncateStr(fmt.Sprintf("#%d [%s] %s", td.Index, td.ToolID, td.User), w-4) + "\n")
		}
	}

	b.WriteString("\n" + t.DimText.Render("t toggle · p pin · v preview · c clear · s save · Esc tutup"))
	return b.String()
}

func renderBar(pct, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := (pct * width) / 100
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func formatResetTimePtr(ts *time.Time) string {
	if ts == nil {
		return "(Full)"
	}
	rem := time.Until(*ts)
	if rem <= 0 {
		return "(Resetting)"
	}
	d := int(rem.Hours()) / 24
	h := int(rem.Hours()) % 24
	m := int(rem.Minutes()) % 60
	if d > 0 {
		return fmt.Sprintf("(reset %dd %dh)", d, h)
	}
	return fmt.Sprintf("(reset %dh %dm)", h, m)
}

func (m *ModalState) viewNineRouter(t Theme, w int) string {
	var b strings.Builder
	snap := m.NineRouter
	if snap.Port <= 0 {
		snap.Port = ninerouter.DefaultPort
	}
	if snap.ServerURL == "" {
		snap.ServerURL = fmt.Sprintf("http://localhost:%d", snap.Port)
	}

	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Accent).Render(truncateStr("9Router Gateway (/9router)", w)))
	b.WriteString("\n\n")

	// Top section: status notification + Activate / Deactivate button.
	var statusLine, btnLabel string
	switch snap.Status {
	case ninerouter.StatusActive:
		verSuffix := ""
		if snap.Version != "" {
			verSuffix = " · v" + snap.Version
		}
		statusLine = t.ProcessDone.Render(fmt.Sprintf("● Active — Running at %s%s", snap.ServerURL, verSuffix))
		btnLabel = "[ Deactivate 9Router ]"
	case ninerouter.StatusStarting:
		statusLine = t.ProcessPending.Render(fmt.Sprintf("◐ Starting — Launching 9Router on port %d...", snap.Port))
		btnLabel = "[ Deactivate 9Router ]"
	default:
		statusLine = t.DimText.Render(fmt.Sprintf("○ Inactive — 9Router is stopped (port %d)", snap.Port))
		btnLabel = "[ Activate 9Router ]"
	}
	b.WriteString(ansi.Truncate(statusLine, w, "...") + "\n")

	btnText := truncateStr("  "+btnLabel, w)
	if m.SelIdx == 0 {
		b.WriteString(t.PopupSel.Width(w).Render(btnText))
	} else {
		b.WriteString(btnText)
	}
	b.WriteByte('\n')

	if m.NineRouterNotice != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(t.Warning).Render(truncateStr("• "+m.NineRouterNotice, w)) + "\n")
	}
	if snap.Err != "" {
		b.WriteString(t.ProcessFail.Render(truncateStr("✗ "+snap.Err, w)) + "\n")
	}

	// Clear divider separating top Activate/Deactivate control from terminal output below.
	b.WriteString(t.Divider.Render(strings.Repeat("─", w)) + "\n")

	switch snap.Status {
	case ninerouter.StatusActive:
		bannerW := 40
		if w < bannerW {
			bannerW = w
		}
		rule := strings.Repeat("=", bannerW)
		verTitle := "Choose Interface"
		if snap.Version != "" {
			verTitle = fmt.Sprintf("Choose Interface (v%s)", snap.Version)
		}
		b.WriteString(lipgloss.NewStyle().Foreground(t.Warning).Render(rule) + "\n")
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(t.Warning).Render(truncateStr("  "+verTitle, w)) + "\n")
		b.WriteString(ansi.Truncate("  🚀 Server: "+t.ProcessDone.Render(snap.ServerURL), w, "...") + "\n")
		b.WriteString(lipgloss.NewStyle().Foreground(t.Warning).Render(rule) + "\n\n")

		items := snap.MenuItems()
		for i, it := range items {
			rowIdx := i + 1
			if m.SelIdx == rowIdx {
				line := fmt.Sprintf(" ★ %s", it.Label)
				b.WriteString(t.PopupSel.Width(w).Render(truncateStr(line, w)))
			} else {
				line := fmt.Sprintf("  ☆ %s", it.Label)
				b.WriteString(truncateStr(line, w))
			}
			b.WriteByte('\n')
		}

	case ninerouter.StatusStarting:
		b.WriteString("Starting 9Router server...\n")
		if len(snap.Logs) > 0 {
			b.WriteByte('\n')
			start := len(snap.Logs) - 5
			if start < 0 {
				start = 0
			}
			for _, l := range snap.Logs[start:] {
				b.WriteString("  " + t.DimText.Render(truncateStr(l, w-2)) + "\n")
			}
		}

	default:
		if !snap.Installed {
			b.WriteString(t.ProcessFail.Render(truncateStr("9router CLI not found in PATH.", w)) + "\n")
			b.WriteString(t.DimText.Render(truncateStr("Install: npm i -g 9router", w)) + "\n")
		} else {
			b.WriteString(t.DimText.Render(truncateStr("9Router is inactive. Select Activate above to start.", w)) + "\n")
		}
		if len(snap.Logs) > 0 {
			b.WriteByte('\n')
			b.WriteString(t.DimText.Render(truncateStr("Last terminal output:", w)) + "\n")
			start := len(snap.Logs) - 3
			if start < 0 {
				start = 0
			}
			for _, l := range snap.Logs[start:] {
				b.WriteString("  " + t.DimText.Render(truncateStr(l, maxInt(6, w-2))) + "\n")
			}
		}
	}

	b.WriteString("\n" + t.DimText.Render(truncateStr("↑/↓ navigate · Enter select · r refresh · Esc close", w)))
	return b.String()
}
