package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/store"
	"nabe/internal/theme"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type BuildInfo struct {
	Version, Commit, Platform string
}

func Run(args []string, build BuildInfo) int {
	if err := run(args, build); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "nabe:", err)
		return 1
	}
	return 0
}

func run(args []string, build BuildInfo) error {
	command := ""
	if len(args) > 0 && (args[0] == "doctor" || args[0] == "setup") {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("nabe", flag.ContinueOnError)
	appRoot := flags.String("app-root", "", "application root (default: executable directory)")
	configPath := flags.String("config", "", "configuration file (default: conf/nabe.toml)")
	root := flags.String("root", "", "scan this recording directory on startup")
	language := flags.String("lang", "", "interface language (en or zh)")
	showVersion := flags.Bool("version", false, "print version, commit and build platform")
	check := flags.Bool("check", false, "initialize and check the runtime without opening the TUI")
	importPath := flags.String("import-config", "", "import legacy .conf settings into conf/nabe.toml and exit")
	download := flags.Bool("download", false, "setup: download and install missing dependencies")
	rescan := flags.Bool("rescan", false, "setup: run only the local dependency check")
	manual := flags.Bool("manual", false, "setup: print checksums and manual installation commands")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: nabe [options] | nabe doctor [options] | nabe setup [--download | --rescan | --manual] [options]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if command == "" && (flags.Arg(0) == "doctor" || flags.Arg(0) == "setup") {
		command = flags.Arg(0)
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return err
		}
	}
	setupOptions := 0
	for _, option := range []*bool{download, rescan, manual} {
		if *option {
			setupOptions++
		}
	}
	if flags.NArg() != 0 || (*language != "" && *language != "en" && *language != "zh") ||
		setupOptions > 1 || (setupOptions > 0 && command != "setup") ||
		(command != "" && (*check || *importPath != "")) {
		return errors.New("invalid arguments (see --help)")
	}
	if *showVersion {
		if build.Platform == "" {
			build.Platform = runtime.GOOS + "/" + runtime.GOARCH
		}
		fmt.Printf("nabe %s (commit %s, %s)\n", build.Version, build.Commit, build.Platform)
		return nil
	}

	base, err := applicationRoot(*appRoot)
	if err != nil {
		return err
	}
	layout := config.Layout(base)
	dirs, err := layout.Prepare()
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := directoryAccess(dir, dir == layout.Tools()); err != nil {
			return fmt.Errorf("runtime directory %s: %w", dir, err)
		}
	}
	if *importPath != "" {
		path, err := filepath.Abs(*importPath)
		if err != nil {
			return err
		}
		return importLegacy(layout, path)
	}

	path := layout.Path(*configPath)
	if path == "" {
		path = layout.Config()
		if err := config.CreateDefault(path); err != nil {
			return fmt.Errorf("create config %s: %w", path, err)
		}
	}
	c, err := config.Load(base, path)
	if err != nil {
		return fmt.Errorf("load config %s: %w", path, err)
	}
	manager := deps.Manager{
		Base: base, Bin: layout.Tools(), Temp: layout.Temp(), Legacy: c.Tools, Explicit: c.ExplicitTools,
		SearchFile: layout.Path("conf/dependency-paths.toml"),
	}
	if *manual {
		return printManual(manager)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	report, reportErr := checkDependencies(ctx, manager)
	interrupted := ctx.Err()
	cancel() // Bubble Tea takes ownership of terminal signals in interactive mode.
	if interrupted != nil {
		return interrupted
	}
	if command == "doctor" || *rescan || *download {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		return dependencyCLI(ctx, c, manager, report, reportErr, command == "doctor", *download)
	}

	scan := c.Initial
	if *root != "" {
		scan = layout.Path(*root)
	}
	palette, themeErr := theme.Load(c.ThemeFile)
	if os.Getenv("WT_SESSION") != "" && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		lipgloss.SetColorProfile(termenv.TrueColor)
	}
	m := newModel()
	m.dependencyManager, m.dependencies = &manager, report
	c.ResolvedTools = report.Paths()
	m.config, m.settings = c, c
	m.root, m.encoder, m.version = c.Source, encoder, build.Version
	m.setLanguage(c.Language)
	if *language != "" {
		m.setLanguage(*language)
	}
	m.skin = palette.Styles()
	if command == "setup" {
		m.setup = m.newSetup(setupStandalone, reportErr)
		return runTUI(m)
	}
	if *check && (report.Missing() > 0 || reportErr != nil) {
		printDependencies(report)
		return errors.Join(missingDependencies(report), reportErr)
	}

	index := &fileIndex{settings: c, probes: make(chan struct{}, 1)}
	db, err := index.open()
	if db != nil {
		defer db.Close()
	}
	if err != nil {
		return fmt.Errorf("open SQLite database %s: %w", c.DatabaseFile, err)
	}
	m.persistence = index
	var fontErr error
	if c.FontFile != "" {
		font, err := os.Open(c.FontFile)
		if err == nil {
			font.Close()
		} else {
			fontErr = fmt.Errorf("danmaku font %s: %w", c.FontFile, err)
		}
	}
	if *check {
		if err := errors.Join(checkMedia(c, scan), themeErr, fontErr); err != nil {
			return err
		}
		fmt.Printf("Runtime ready. Config %s, SQLite %s\n", path, c.DatabaseFile)
		return nil
	}

	if themeErr != nil {
		m.notify("status.theme_failed", themeErr)
	}
	if fontErr != nil {
		m.notify("status.config_failed", fontErr)
	}
	if *root == "" {
		m.startup, m.browsePath = true, c.Initial
	} else {
		m.rootOverride = scan
	}
	if report.Missing() > 0 {
		m.setup = m.newSetup(setupStartup, reportErr)
	} else if reportErr != nil {
		m.notify("status.dependencies_check", reportErr)
	}
	return runTUI(m)
}

func runTUI(m *model) error {
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if m.setup != nil && m.setup.cancel != nil {
		m.setup.cancel()
		for range m.setup.events {
		}
	}
	m.cancelBackground()
	return err
}

func applicationRoot(override string) (string, error) {
	if override != "" {
		path, err := filepath.Abs(override)
		if err != nil {
			return "", err
		}
		return config.ResolvePath(path)
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	return filepath.Dir(executable), nil
}

func importLegacy(layout config.Layout, path string) error {
	if _, err := os.Lstat(layout.Config()); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, legacyDatabase, err := config.LegacyTOML(string(layout), path)
	if err != nil {
		return err
	}
	if legacyDatabase != "" {
		if _, err := os.Stat(legacyDatabase); err == nil {
			if err := localDatabase(layout.Database()); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := store.Copy(ctx, legacyDatabase, layout.Database()); err != nil {
				return fmt.Errorf("copy legacy database %s: %w", legacyDatabase, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return config.CreateFile(layout.Config(), data)
}

func checkMedia(c config.Settings, source string) error {
	scoped, _, err := c.Scope(source)
	if err != nil {
		return err
	}
	output := scoped.Output
	if err := directoryAccess(source, true); err != nil {
		return fmt.Errorf("recording directory %s is unavailable (check the path or NAS mount): %w", source, err)
	}
	if err := checkPath(output); err != nil {
		return fmt.Errorf("output directory %s: %w", output, err)
	}
	for parent := output; ; parent = filepath.Dir(parent) {
		if err := directoryAccess(parent, false); !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			if err != nil {
				return fmt.Errorf("cannot write to output directory %s: %w", parent, err)
			}
			return nil
		}
	}
}
