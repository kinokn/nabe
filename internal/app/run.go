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

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"
	"nabe/internal/theme"
	"nabe/internal/tui"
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
	language := flags.String("lang", "", "interface language (en or zh)")
	showVersion := flags.Bool("version", false, "print version, commit and build platform")
	check := flags.Bool("check", false, "initialize and check the runtime without opening the TUI")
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
		(command != "" && *check) {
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
		if err := filesystem.DirectoryAccess(dir, dir == layout.Tools()); err != nil {
			return fmt.Errorf("runtime directory %s: %w", dir, err)
		}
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
		Base: base, Bin: layout.Tools(), Temp: layout.Temp(), ToolDir: c.Tools, Explicit: c.ToolOverrides(),
		SearchFile: layout.Path("conf/dependency-paths.toml"),
	}
	if *manual {
		return printManual(manager)
	}
	backgroundCheck := command == "" && !*check && c.Source != ""
	var report deps.Report
	var reportErr error
	if !backgroundCheck {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		report, reportErr = manager.Check(ctx)
		interrupted := ctx.Err()
		cancel() // Bubble Tea takes ownership of terminal signals in interactive mode.
		if interrupted != nil {
			return interrupted
		}
	}
	if command == "doctor" || *rescan || *download {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		return dependencyCLI(ctx, c, manager, report, reportErr, command == "doctor", *download)
	}

	palette, themeErr := theme.Load(c.ThemeFile)
	c.ResolvedTools = report.Paths()
	opts := tui.Options{
		Settings: c, Styles: palette.Styles(), Manager: &manager, Dependencies: report, DependencyErr: reportErr,
		Language: *language, Version: build.Version, ConfigPath: path, BackgroundDependencyCheck: backgroundCheck,
	}
	if command == "setup" {
		opts.SetupOnly = true
		return tui.Run(opts)
	}
	if *check && (report.Missing() > 0 || reportErr != nil) {
		printDependencies(report)
		return errors.Join(missingDependencies(report), reportErr)
	}

	db, err := openStore(context.Background(), c)
	if err != nil {
		return fmt.Errorf("open SQLite database %s: %w", c.DatabaseFile, err)
	}
	defer db.Close()
	opts.Store, opts.Index = db, scanner.NewIndex(db)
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
		if err := errors.Join(scanner.CheckMedia(c), themeErr, fontErr); err != nil {
			return err
		}
		fmt.Printf("Runtime ready. Config %s, SQLite %s\n", path, c.DatabaseFile)
		return nil
	}

	opts.ThemeErr, opts.FontErr = themeErr, fontErr
	return tui.Run(opts)
}

func applicationRoot(override string) (string, error) {
	if override != "" {
		path, err := filepath.Abs(override)
		if err != nil {
			return "", err
		}
		return filesystem.ResolvePath(path)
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
