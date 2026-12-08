package ninerouter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultPort       = 20128
	maxLogLines       = 40
	portProbeTimeout  = 350 * time.Millisecond
	startReadyTimeout = 15 * time.Second
)

// Status represents the lifecycle state of 9Router.
type Status string

const (
	StatusInactive Status = "inactive"
	StatusStarting Status = "starting"
	StatusActive   Status = "active"
)

// MenuAction identifies an item in 9Router's Choose Interface menu.
type MenuAction string

const (
	ActionUpdate     MenuAction = "update"
	ActionWebUI      MenuAction = "web"
	ActionTerminalUI MenuAction = "terminal"
	ActionHideTray   MenuAction = "hide"
	ActionExit       MenuAction = "exit"
)

// MenuItem describes one selectable entry in the Choose Interface menu.
type MenuItem struct {
	Action MenuAction
	Label  string
}

// Snapshot is an immutable point-in-time view of 9Router state for TUI rendering.
type Snapshot struct {
	Installed     bool
	BinPath       string
	PackageDir    string
	Status        Status
	Port          int
	Version       string
	LatestVersion string
	ServerURL     string
	DashboardURL  string
	Logs          []string
	Err           string
	PID           int
}

// MenuItems returns the Choose Interface menu items matching 9router's CLI.
func (s Snapshot) MenuItems() []MenuItem {
	items := make([]MenuItem, 0, 5)
	if s.LatestVersion != "" && compareSemver(s.LatestVersion, s.Version) > 0 {
		cur := s.Version
		if cur == "" {
			cur = "unknown"
		}
		items = append(items, MenuItem{
			Action: ActionUpdate,
			Label:  fmt.Sprintf("Update to v%s (current: v%s)", s.LatestVersion, cur),
		})
	}
	items = append(items,
		MenuItem{Action: ActionWebUI, Label: "Web UI (Open in Browser)"},
		MenuItem{Action: ActionTerminalUI, Label: "Terminal UI (Interactive CLI)"},
		MenuItem{Action: ActionHideTray, Label: "Hide to Tray (Background)"},
		MenuItem{Action: ActionExit, Label: "Exit"},
	)
	return items
}

type pidRecord struct {
	CLIPID    int    `json:"cliPid"`
	ServerPID int    `json:"serverPid"`
	Port      int    `json:"port"`
	Exe       string `json:"exe"`
}

// Manager controls discovery, startup, log capture, and shutdown of 9router.
type Manager struct {
	mu            sync.Mutex
	port          int
	binPath       string
	pkgDir        string
	version       string
	latestVersion string
	status        Status
	serverURL     string
	logs          []string
	lastErr       string
	cmd           *exec.Cmd
	managedPID    int
	startCancel   context.CancelFunc

	lookPathFn func(string) (string, error)
	dialPortFn func(int) bool
	httpClient *http.Client
}

// NewManager creates a 9Router Manager using the default port (20128).
func NewManager() *Manager {
	return &Manager{
		port:       DefaultPort,
		status:     StatusInactive,
		lookPathFn: exec.LookPath,
		dialPortFn: defaultDialPort,
		httpClient: &http.Client{Timeout: 3 * time.Second},
	}
}

// NewIsolatedManager creates a Manager with custom probe functions (used in tests).
func NewIsolatedManager(lookPath func(string) (string, error), dialPort func(int) bool) *Manager {
	m := NewManager()
	if lookPath != nil {
		m.lookPathFn = lookPath
	}
	if dialPort != nil {
		m.dialPortFn = dialPort
	}
	return m
}

// Probe refreshes binary discovery, version, and whether 9router is currently running.
func (m *Manager) Probe() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshBinaryLocked()
	m.refreshRunningLocked()
	return m.snapshotLocked()
}

// Snapshot returns the current cached state without blocking on network/process checks.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// SetLatestVersion stores a discovered newer npm version if valid.
func (m *Manager) SetLatestVersion(ver string) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if ver != "" && compareSemver(ver, m.version) > 0 {
		m.latestVersion = ver
	} else {
		m.latestVersion = ""
	}
	return m.snapshotLocked()
}

// CheckUpdate queries npm registry for the latest 9router version.
func (m *Manager) CheckUpdate(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.npmjs.org/9router/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("registry status %d", resp.StatusCode)
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(payload.Version), "v"), nil
}

// Start launches `9router --tray --skip-update -p <port>` and waits until the server port accepts connections.
func (m *Manager) Start(ctx context.Context) Snapshot {
	m.mu.Lock()
	m.refreshBinaryLocked()
	if m.binPath == "" {
		m.lastErr = "9router binary not found in PATH (install: npm i -g 9router)"
		m.status = StatusInactive
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap
	}
	m.refreshRunningLocked()
	if m.status == StatusActive {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap
	}
	if m.status == StatusStarting {
		snap := m.snapshotLocked()
		m.mu.Unlock()
		return snap
	}

	port := m.port
	if port <= 0 {
		port = DefaultPort
		m.port = port
	}
	binPath := m.binPath
	ver := m.version
	runCtx, cancel := context.WithCancel(ctx)
	m.startCancel = cancel
	m.status = StatusStarting
	m.lastErr = ""
	m.logs = nil
	m.appendLogLocked(fmt.Sprintf("Starting 9router v%s on port %d...", nonEmpty(ver, "unknown"), port))
	m.mu.Unlock()

	cmd := exec.Command(binPath, "--tray", "--skip-update", "-p", strconv.Itoa(port))
	stdout, errPipeOut := cmd.StdoutPipe()
	stderr, errPipeErr := cmd.StderrPipe()
	if errPipeOut != nil || errPipeErr != nil {
		m.mu.Lock()
		m.status = StatusInactive
		m.lastErr = "failed to attach 9router output pipes"
		m.startCancel = nil
		snap := m.snapshotLocked()
		m.mu.Unlock()
		cancel()
		return snap
	}
	if err := cmd.Start(); err != nil {
		m.mu.Lock()
		m.status = StatusInactive
		m.lastErr = fmt.Sprintf("failed to start 9router: %v", err)
		m.startCancel = nil
		snap := m.snapshotLocked()
		m.mu.Unlock()
		cancel()
		return snap
	}

	m.mu.Lock()
	m.cmd = cmd
	if cmd.Process != nil {
		m.managedPID = cmd.Process.Pid
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go m.capturePipe(stdout, &wg)
	go m.capturePipe(stderr, &wg)

	waitDone := make(chan error, 1)
	go func() {
		wg.Wait()
		waitDone <- cmd.Wait()
	}()

	deadline := time.NewTimer(startReadyTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	for {
		if m.dialPortFn(port) {
			m.mu.Lock()
			m.status = StatusActive
			m.serverURL = fmt.Sprintf("http://localhost:%d", port)
			m.lastErr = ""
			m.startCancel = nil
			snap := m.snapshotLocked()
			m.mu.Unlock()
			go m.watchProcessExit(cmd, waitDone)
			return snap
		}

		select {
		case err := <-waitDone:
			// Process exited before port became ready; check once more in case it spawned a detached daemon.
			if m.dialPortFn(port) {
				m.mu.Lock()
				m.status = StatusActive
				m.serverURL = fmt.Sprintf("http://localhost:%d", port)
				m.cmd = nil
				m.managedPID = 0
				m.startCancel = nil
				snap := m.snapshotLocked()
				m.mu.Unlock()
				return snap
			}
			m.mu.Lock()
			m.cmd = nil
			m.managedPID = 0
			m.startCancel = nil
			m.status = StatusInactive
			if err != nil {
				m.lastErr = fmt.Sprintf("9router exited: %v", err)
			} else {
				m.lastErr = "9router exited before server became ready"
			}
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap

		case <-runCtx.Done():
			_ = m.Stop(context.Background())
			return m.Probe()

		case <-deadline.C:
			_ = m.Stop(context.Background())
			m.mu.Lock()
			m.status = StatusInactive
			m.lastErr = fmt.Sprintf("timed out waiting for 9router server on port %d", port)
			m.startCancel = nil
			snap := m.snapshotLocked()
			m.mu.Unlock()
			return snap

		case <-ticker.C:
		}
	}
}

func (m *Manager) watchProcessExit(cmd *exec.Cmd, waitDone <-chan error) {
	err := <-waitDone
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == cmd {
		m.cmd = nil
		m.managedPID = 0
	}
	if !m.dialPortFn(m.port) {
		m.status = StatusInactive
		if err != nil && m.lastErr == "" {
			m.lastErr = fmt.Sprintf("9router stopped (%v)", err)
		}
	}
}

// Stop shuts down any managed or PID-recorded 9router instance and waits briefly for port release.
func (m *Manager) Stop(ctx context.Context) Snapshot {
	m.mu.Lock()
	cancel := m.startCancel
	m.startCancel = nil
	cmd := m.cmd
	managedPID := m.managedPID
	port := m.port
	if port <= 0 {
		port = DefaultPort
	}
	m.cmd = nil
	m.managedPID = 0
	m.appendLogLocked("Stopping 9router...")
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	if cmd != nil && cmd.Process != nil {
		killPIDSafe(cmd.Process.Pid, "node")
	} else if managedPID > 0 {
		killPIDSafe(managedPID, "node")
	}

	pidFile := launcherPIDFilePath()
	if rec, ok := readPIDRecord(pidFile); ok {
		if rec.ServerPID > 0 {
			killPIDSafe(rec.ServerPID, rec.Exe)
		}
		if rec.CLIPID > 0 {
			killPIDSafe(rec.CLIPID, rec.Exe)
		}
		_ = os.Remove(pidFile)
	}

	// Also clean up any tunnel PID files managed by 9router.
	for _, tf := range []string{"cloudflared.pid", "tailscale.pid"} {
		p := filepath.Join(appDataDir(), "tunnel", tf)
		if data, err := os.ReadFile(p); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			_ = os.Remove(p)
		}
	}

	deadline := time.Now().Add(2500 * time.Millisecond)
stopWait:
	for time.Now().Before(deadline) {
		if !m.dialPortFn(port) {
			break
		}
		select {
		case <-ctx.Done():
			break stopWait
		case <-time.After(80 * time.Millisecond):
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshRunningLocked()
	if m.status == StatusInactive {
		m.lastErr = ""
		m.appendLogLocked("9router stopped.")
	} else {
		m.lastErr = fmt.Sprintf("port %d is still in use", port)
	}
	return m.snapshotLocked()
}

// TerminalUICommand builds an *exec.Cmd that launches 9router's interactive Terminal UI directly.
func (m *Manager) TerminalUICommand() (*exec.Cmd, error) {
	m.mu.Lock()
	m.refreshBinaryLocked()
	pkgDir := m.pkgDir
	port := m.port
	if port <= 0 {
		port = DefaultPort
	}
	m.mu.Unlock()

	if pkgDir == "" {
		return nil, errors.New("9router package directory not found")
	}
	termUIPath := filepath.Join(pkgDir, "src", "cli", "terminalUI.js")
	if _, err := os.Stat(termUIPath); err != nil {
		return nil, fmt.Errorf("9router terminalUI module missing: %w", err)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if m.binPath != "" {
			candidate := filepath.Join(filepath.Dir(m.binPath), "node")
			if _, stErr := os.Stat(candidate); stErr == nil {
				nodeBin = candidate
			}
		}
		if nodeBin == "" {
			return nil, errors.New("node binary not found in PATH")
		}
	}
	script := `const { startTerminalUI } = require(process.argv[1]); startTerminalUI(Number(process.argv[2])).then(() => process.exit(0)).catch((e) => { console.error(e && e.message ? e.message : e); process.exit(1); });`
	return exec.Command(nodeBin, "-e", script, termUIPath, strconv.Itoa(port)), nil
}

// UpdateCommand builds an *exec.Cmd that runs npm install -g 9router@latest.
func (m *Manager) UpdateCommand() (*exec.Cmd, error) {
	npmBin, err := exec.LookPath("npm")
	if err != nil {
		return nil, errors.New("npm not found in PATH")
	}
	return exec.Command("sh", "-c", npmBin+` i -g 9router@latest --prefer-online; echo ""; printf "Press Enter to return to OWL-AGENT..."; read _`), nil
}

// OpenBrowser launches the 9Router dashboard URL in the user's browser.
func (m *Manager) OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func (m *Manager) capturePipe(r io.Reader, wg *sync.WaitGroup) {
	defer wg.Done()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 8192), 64*1024)
	for sc.Scan() {
		line := cleanTerminalLine(sc.Text())
		if line == "" {
			continue
		}
		m.mu.Lock()
		m.appendLogLocked(line)
		m.mu.Unlock()
	}
}

func (m *Manager) appendLogLocked(line string) {
	m.logs = append(m.logs, line)
	if len(m.logs) > maxLogLines {
		m.logs = append([]string(nil), m.logs[len(m.logs)-maxLogLines:]...)
	}
}

func (m *Manager) refreshBinaryLocked() {
	if m.binPath == "" {
		if p, err := m.lookPathFn("9router"); err == nil && p != "" {
			m.binPath = p
		}
	}
	if m.binPath == "" {
		return
	}
	if m.pkgDir == "" {
		if resolved, err := filepath.EvalSymlinks(m.binPath); err == nil {
			m.pkgDir = filepath.Dir(resolved)
		}
	}
	if m.version == "" && m.pkgDir != "" {
		m.version = readPackageVersion(m.pkgDir)
	}
}

func (m *Manager) refreshRunningLocked() {
	port := m.port
	if port <= 0 {
		port = DefaultPort
		m.port = port
	}
	if rec, ok := readPIDRecord(launcherPIDFilePath()); ok && rec.Port > 0 {
		port = rec.Port
		m.port = port
	}
	if m.dialPortFn(port) {
		m.status = StatusActive
		m.serverURL = fmt.Sprintf("http://localhost:%d", port)
		return
	}
	if m.status != StatusStarting {
		m.status = StatusInactive
		m.serverURL = fmt.Sprintf("http://localhost:%d", port)
	}
}

func (m *Manager) snapshotLocked() Snapshot {
	port := m.port
	if port <= 0 {
		port = DefaultPort
	}
	srv := m.serverURL
	if srv == "" {
		srv = fmt.Sprintf("http://localhost:%d", port)
	}
	logsCopy := append([]string(nil), m.logs...)
	return Snapshot{
		Installed:     m.binPath != "",
		BinPath:       m.binPath,
		PackageDir:    m.pkgDir,
		Status:        m.status,
		Port:          port,
		Version:       m.version,
		LatestVersion: m.latestVersion,
		ServerURL:     srv,
		DashboardURL:  srv + "/dashboard",
		Logs:          logsCopy,
		Err:           m.lastErr,
		PID:           m.managedPID,
	}
}

func defaultDialPort(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), portProbeTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func appDataDir() string {
	if runtime.GOOS == "windows" {
		if v := os.Getenv("APPDATA"); v != "" {
			return filepath.Join(v, "9router")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".9router"
	}
	return filepath.Join(home, ".9router")
}

func launcherPIDFilePath() string {
	return filepath.Join(appDataDir(), "launcher.pid")
}

func readPIDRecord(path string) (pidRecord, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return pidRecord{}, false
	}
	var rec pidRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return pidRecord{}, false
	}
	if rec.CLIPID <= 0 && rec.ServerPID <= 0 {
		return pidRecord{}, false
	}
	return rec, true
}

func killPIDSafe(pid int, expectedExe string) {
	if pid <= 0 {
		return
	}
	if runtime.GOOS == "linux" && expectedExe != "" {
		exeLink, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		if err == nil {
			base := strings.TrimSuffix(strings.ToLower(filepath.Base(exeLink)), ".exe")
			want := strings.TrimSuffix(strings.ToLower(expectedExe), ".exe")
			if base != want && base != "9router" {
				return
			}
		}
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	time.Sleep(120 * time.Millisecond)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func readPackageVersion(pkgDir string) string {
	data, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return ""
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(pkg.Version), "v")
}

func cleanTerminalLine(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	i := 0
	for i < len(raw) {
		c := raw[i]
		if c == 0x1b {
			i++
			if i < len(raw) && raw[i] == '[' {
				i++
				for i < len(raw) && (raw[i] < 0x40 || raw[i] > 0x7e) {
					i++
				}
				if i < len(raw) {
					i++
				}
				continue
			}
			continue
		}
		if c == '\r' {
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return strings.TrimSpace(b.String())
}

func compareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func parseSemver(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
