package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"owl-agent/internal/acp"
	"owl-agent/internal/backend"
	"owl-agent/internal/backend/antigravity"
	"owl-agent/internal/backend/claude"
	"owl-agent/internal/config"
	"owl-agent/internal/debuglog"
	"owl-agent/internal/detect"
	"owl-agent/internal/knowledge"
	"owl-agent/internal/tui"
)

var version = "dev"

const minAgyVersion = "1.5.25"

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type cliOptions struct {
	tool       string
	agyPath    string
	claudePath string
	debug      bool
	session    string
	resume     string
	version    bool
	noColor    bool
	plain      bool
	cwd        string
	addDirs    stringSliceFlag
	model      string
	agent      string
	mode       string
	rulesDir       string
	noDefaultRules bool
	noMemory       bool
	sandbox        bool
}

func main() {
	if err := backend.EnableSubreaper(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: subreaper init: %v\n", err)
	}

	var opts cliOptions
	flag.StringVar(&opts.tool, "tool", "", "Preferred AI CLI backend (claude|agy|antigravity)")
	flag.StringVar(&opts.agyPath, "agy-path", "", "Path to agy binary")
	flag.StringVar(&opts.claudePath, "claude-path", "", "Path to claude binary")
	flag.BoolVar(&opts.debug, "debug", false, "Write JSON-RPC debug traffic to ~/.local/state/owl/")
	flag.StringVar(&opts.session, "session", "", "Resume/load an existing session ID on startup")
	flag.StringVar(&opts.resume, "resume", "", "Alias for --session")
	flag.BoolVar(&opts.version, "version", false, "Print version and exit")
	flag.BoolVar(&opts.noColor, "no-color", false, "Disable terminal colors")
	flag.BoolVar(&opts.plain, "plain", false, "Run a single prompt in plain non-TUI mode")
	flag.StringVar(&opts.cwd, "cwd", "", "Working directory for the session")
	flag.Var(&opts.addDirs, "add-dir", "Add an additional workspace directory (repeatable)")
	flag.StringVar(&opts.model, "model", "", "Initial model ID")
	flag.StringVar(&opts.agent, "agent", "", "Agent name passed to agy acp")
	flag.StringVar(&opts.mode, "mode", "", "Initial execution mode (default|accept-edits|auto|plan)")
	flag.StringVar(&opts.rulesDir, "rules-dir", "", "Directory containing all-md AI rule/skill markdown files")
	flag.BoolVar(&opts.noDefaultRules, "no-default-rules", false, "Disable built-in embedded default all-md rules")
	flag.BoolVar(&opts.noMemory, "no-memory", false, "Disable cross-tool switch memory for this session")
	flag.BoolVar(&opts.sandbox, "sandbox", false, "Run agy acp with --sandbox")
	registerDebugFlags()
	flag.Parse()

	if opts.version {
		fmt.Printf("owl-agent %s\n", version)
		return
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(128 << 20)
	}
	startDebugServices()
	if opts.session == "" && opts.resume != "" {
		opts.session = opts.resume
	}

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	cwd := opts.cwd
	if cwd == "" {
		cwd, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "getwd: %v\n", err)
			os.Exit(1)
		}
	} else {
		cwd, err = filepath.Abs(cwd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "resolve cwd: %v\n", err)
			os.Exit(1)
		}
	}

	logger, err := debuglog.New(opts.debug)
	if err != nil {
		fmt.Fprintf(os.Stderr, "debug log: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = logger.Close() }()

	if args := flag.Args(); len(args) > 0 && args[0] == "rules" {
		if err := runRulesCmd(args[1:], opts, cfg, cwd); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if opts.plain {
		agyPath, err := config.ResolveAgyPath(opts.agyPath, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		promptText, err := readPlainPrompt(flag.Args())
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(2)
		}
		if err := runPlain(opts, cfg, agyPath, cwd, promptText, logger); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runTUI(opts, cfg, cwd, logger); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func runTUI(opts cliOptions, cfg config.Config, cwd string, logger *debuglog.Logger) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	memCfg := cfg.EffectiveMemoryConfig()
	if opts.noMemory {
		memCfg.Enabled = false
	}

	initialSID := opts.session
	switchFactory := func(fctx context.Context, toolID string, resumeID backend.SessionID, silent bool) (backend.Backend, backend.SessionState, bool, string, error) {
		norm := config.NormalizeToolID(toolID)
		var adapter backend.Backend
		var binPath, warn string
		switch norm {
		case "antigravity":
			p, err := config.ResolveAgyPath(opts.agyPath, cfg)
			if err != nil {
				return nil, backend.SessionState{}, false, "", err
			}
			binPath = p
			adapter = antigravity.New()
		case "claude":
			p, err := config.ResolveClaudePath(opts.claudePath, cfg)
			if err != nil {
				return nil, backend.SessionState{}, false, "", err
			}
			binPath = p
			adapter = claude.New()
		default:
			return nil, backend.SessionState{}, false, "", fmt.Errorf("AI tool tidak dikenal: %s", toolID)
		}

		err := adapter.Start(fctx, backend.StartOptions{
			BinPath: binPath,
			Agent:   opts.agent,
			Mode:    backend.Mode(opts.mode),
			Sandbox: opts.sandbox,
			AddDirs: opts.addDirs,
			Logger:  logger,
		})
		if err != nil {
			return nil, backend.SessionState{}, false, "", err
		}
		if norm == "antigravity" {
			warn = checkAgyVersionWarning(adapter.Version(), minAgyVersion)
		}

		var st backend.SessionState
		var resumed bool
		if initialSID != "" {
			sid := initialSID
			initialSID = ""
			st, err = adapter.ResumeSession(fctx, backend.SessionID(sid), cwd)
			resumed = err == nil
		} else if resumeID != "" && memCfg.ResumeNative {
			if silent {
				if sr, ok := adapter.(backend.SilentResumer); ok {
					st, err = sr.SilentResumeSession(fctx, resumeID, cwd)
					resumed = err == nil
				} else {
					err = backend.ErrUnsupported
				}
			} else {
				st, err = adapter.ResumeSession(fctx, resumeID, cwd)
				resumed = err == nil
			}
			// Fallback cleanly to a fresh session if native resume fails.
			if err != nil {
				st, err = adapter.NewSession(fctx, backend.SessionOptions{
					CWD:   cwd,
					Model: opts.model,
					Mode:  backend.Mode(opts.mode),
				})
				resumed = false
			}
		} else {
			st, err = adapter.NewSession(fctx, backend.SessionOptions{
				CWD:   cwd,
				Model: opts.model,
				Mode:  backend.Mode(opts.mode),
			})
		}
		if err != nil {
			_ = adapter.Close()
			return nil, backend.SessionState{}, false, warn, err
		}
		return adapter, st, resumed, warn, nil
	}

	factory := func(fctx context.Context, toolID string) (backend.Backend, backend.SessionState, string, error) {
		b, st, _, warn, err := switchFactory(fctx, toolID, "", false)
		return b, st, warn, err
	}

	return tui.Run(ctx, tui.RunConfig{
		InitialSessionID: opts.session,
		InitialModel:     opts.model,
		InitialMode:      opts.mode,
		PreferredTool:    config.ResolveTool(opts.tool, cfg),
		RulesDir:         config.ResolveRulesDir(opts.rulesDir, cfg),
		NoDefaultRules:   opts.noDefaultRules,
		MemoryConfig:     memCfg,
		Version:          version,
		CWD:              cwd,
		Config:           cfg,
		NoColor:          opts.noColor,
		DebugPath:        logger.Path(),
		DetectFn: func(dctx context.Context) []detect.ToolStatus {
			return detect.DetectAll(dctx, cfg, opts.agyPath, opts.claudePath)
		},
		BackendFactory:       factory,
		SwitchBackendFactory: switchFactory,
	})
}

func readPlainPrompt(args []string) (string, error) {
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	stat, err := os.Stdin.Stat()
	if err == nil && (stat.Mode()&os.ModeCharDevice) == 0 {
		b, rerr := io.ReadAll(os.Stdin)
		if rerr != nil {
			return "", fmt.Errorf("read stdin prompt: %w", rerr)
		}
		txt := strings.TrimSpace(string(b))
		if txt != "" {
			return txt, nil
		}
	}
	return "", fmt.Errorf("usage: owl --plain [flags] <prompt>")
}

func runPlain(opts cliOptions, cfg config.Config, agyPath, cwd, promptText string, logger *debuglog.Logger) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := acp.NewClient()
	startOpts := acp.StartOptions{
		AgyPath: agyPath,
		Agent:   opts.agent,
		Mode:    opts.mode,
		Sandbox: opts.sandbox,
		AddDirs: opts.addDirs,
		Logger:  logger,
	}
	if err := client.Start(ctx, startOpts); err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	initCtx, initCancel := context.WithTimeout(ctx, 30*time.Second)
	initRes, err := client.Initialize(initCtx)
	initCancel()
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	if warn := checkAgyVersionWarning(initRes.AgentInfo.Version, minAgyVersion); warn != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warn)
	}

	sessCtx, sessCancel := context.WithTimeout(ctx, 30*time.Second)
	var sessRes *acp.SessionNewResult
	if opts.session != "" {
		sessRes, err = client.LoadSession(sessCtx, opts.session, cwd)
	} else {
		sessRes, err = client.NewSession(sessCtx, cwd)
	}
	sessCancel()
	if err != nil {
		return fmt.Errorf("session init: %w", err)
	}

	if opts.model != "" {
		mCtx, mCancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := client.SetConfigOption(mCtx, sessRes.SessionID, "model", opts.model)
		mCancel()
		if err != nil {
			return fmt.Errorf("set model %q: %w", opts.model, err)
		}
	}
	if opts.mode != "" {
		mCtx, mCancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := client.SetConfigOption(mCtx, sessRes.SessionID, "mode", opts.mode)
		mCancel()
		if err != nil {
			return fmt.Errorf("set mode %q: %w", opts.mode, err)
		}
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		for range sigCh {
			_ = client.Cancel(sessRes.SessionID)
			cancel()
		}
	}()

	kb := knowledge.LoadWithOptions(knowledge.LoadOptions{
		CWD:            cwd,
		ExplicitDir:    config.ResolveRulesDir(opts.rulesDir, cfg),
		NoDefaultRules: opts.noDefaultRules,
	})
	kb = kb.FilterActive(cfg.General.AllMDMode, cfg.General.AllMDSelected)
	finalPrompt := backend.FormatPromptText(kb.PromptBlock(), promptText)

	promptDone := make(chan error, 1)
	go func() {
		_, err := client.Prompt(ctx, sessRes.SessionID, finalPrompt)
		promptDone <- err
	}()

	ttyReader := openTTYReader()
	for {
		select {
		case ev := <-client.Events():
			switch e := ev.(type) {
			case acp.ChunkEvent:
				if !e.IsUser {
					fmt.Print(e.Text)
				}
			case acp.ToolCallEvent:
				fmt.Fprintf(os.Stderr, "\n[tool %s: %s]\n", e.Name, e.Title)
			case acp.PermissionEvent:
				if err := handlePlainPermission(client, ttyReader, e); err != nil {
					return err
				}
			case acp.ProcessErrEvent:
				fmt.Fprintf(os.Stderr, "\n[acp error: %v]\n", e.Err)
			case acp.PromptDoneEvent:
				fmt.Println()
				if e.Err != nil {
					return e.Err
				}
				return <-promptDone
			}
		case err := <-promptDone:
			fmt.Println()
			return err
		}
	}
}

func openTTYReader() *bufio.Reader {
	if tty, err := os.Open("/dev/tty"); err == nil {
		return bufio.NewReader(tty)
	}
	return bufio.NewReader(os.Stdin)
}

func handlePlainPermission(client *acp.Client, br *bufio.Reader, e acp.PermissionEvent) error {
	fmt.Fprintf(os.Stderr, "\nPermission requested for tool %q (%s)\n%s\n", e.ToolName, e.Title, e.Args)
	for i, opt := range e.Options {
		fmt.Fprintf(os.Stderr, "  [%d] %s (%s)\n", i+1, opt.Name, opt.Kind)
	}
	fmt.Fprintf(os.Stderr, "Choose [1-%d] or 'c' to cancel: ", len(e.Options))
	line, err := br.ReadString('\n')
	if err != nil {
		_ = client.Cancel(e.SessionID)
		return err
	}
	ans := strings.TrimSpace(strings.ToLower(line))
	if ans == "c" || ans == "cancel" || ans == "" {
		return client.Cancel(e.SessionID)
	}
	if idx, err := strconv.Atoi(ans); err == nil && idx >= 1 && idx <= len(e.Options) {
		return client.RespondPermissionSelected(e.RequestID, e.Options[idx-1].OptionID)
	}
	// Accept y/n shorthand when options are standard allow/deny.
	if ans == "y" || ans == "yes" {
		for _, opt := range e.Options {
			if strings.HasPrefix(opt.Kind, "allow") {
				return client.RespondPermissionSelected(e.RequestID, opt.OptionID)
			}
		}
	}
	if ans == "n" || ans == "no" {
		for _, opt := range e.Options {
			if strings.HasPrefix(opt.Kind, "reject") {
				return client.RespondPermissionSelected(e.RequestID, opt.OptionID)
			}
		}
	}
	return client.RespondPermissionCancelled(e.RequestID)
}

func checkAgyVersionWarning(actual, min string) string {
	if actual == "" {
		return "agy acp did not report a version"
	}
	if compareSemver(actual, min) < 0 {
		return fmt.Sprintf("agy version %s is older than tested minimum %s", actual, min)
	}
	return ""
}

func compareSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < 3; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func runRulesCmd(args []string, opts cliOptions, cfg config.Config, cwd string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: owl rules <list|init>")
	}
	sub := args[0]
	switch sub {
	case "list":
		fs := flag.NewFlagSet("rules list", flag.ContinueOnError)
		noDef := fs.Bool("no-default-rules", opts.noDefaultRules, "Disable built-in embedded default all-md rules")
		rDir := fs.String("rules-dir", opts.rulesDir, "Custom rules directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		bundle := knowledge.LoadWithOptions(knowledge.LoadOptions{
			CWD:            cwd,
			ExplicitDir:    config.ResolveRulesDir(*rDir, cfg),
			NoDefaultRules: *noDef,
		})
		fmt.Printf("Layers (%d):\n", len(bundle.Dirs))
		for _, d := range bundle.Dirs {
			fmt.Printf("  - %s\n", d)
		}
		fmt.Printf("\nRules (%d):\n", len(bundle.Docs))
		if len(bundle.Docs) == 0 {
			fmt.Println("  (none)")
			return nil
		}
		for _, doc := range bundle.Docs {
			fmt.Printf("  - %-28s [%s] %s (%d B)\n", doc.RelPath, doc.SourceDir, doc.Title, doc.Bytes)
		}
		return nil

	case "init":
		fs := flag.NewFlagSet("rules init", flag.ContinueOnError)
		force := fs.Bool("force", false, "Overwrite existing files in target directory")
		dir := fs.String("dir", "", "Target directory (default: ~/.config/owl/all-md)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		target := strings.TrimSpace(*dir)
		if target == "" {
			target = knowledge.DefaultRulesDir()
		}
		created, skipped, err := knowledge.InitDefaultRules(target, *force)
		if err != nil {
			return err
		}
		fmt.Printf("Target: %s\n", target)
		for _, p := range created {
			fmt.Printf("  created: %s\n", p)
		}
		for _, p := range skipped {
			fmt.Printf("  skipped (exists): %s\n", p)
		}
		return nil

	default:
		return fmt.Errorf("unknown rules subcommand %q (expected: list, init)", sub)
	}
}
