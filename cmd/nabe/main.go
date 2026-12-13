package main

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

var (
	version  = "dev"
	commit   = "unknown"
	platform = runtime.GOOS + "/" + runtime.GOARCH
)

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "nabe:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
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
		fmt.Fprintln(flags.Output(), "  nabe         Filter, link and select videos and XML in the workspace")
		fmt.Fprintln(flags.Output(), "  nabe doctor  Check media tools, working directories and NVENC support")
		fmt.Fprintln(flags.Output(), "  nabe setup   Open the media tool wizard")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	// Parse the options on either side of a subcommand.
	command := flags.Arg(0)
	if command == "doctor" || command == "setup" {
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
		fmt.Printf("nabe %s (commit %s, %s)\n", version, commit, platform)
		return nil
	}

	base, err := applicationRoot(*appRoot)
	if err != nil {
		return err
	}
	layout := config.Layout(base)
	if err := layout.Prepare(); err != nil {
		return err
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
		Base: base, Bin: layout.Tools(), Temp: layout.Temp(), ToolDir: c.Tools,
		Explicit: map[string]string{
			deps.FFmpeg:  c.FFmpegPath,
			deps.FFprobe: c.FFprobePath,
			deps.Danmaku: c.DanmakuFactoryPath,
		},
		SearchFile: layout.Path("conf/dependency-paths.toml"),
	}
	if *manual {
		printManual(manager)
		return nil
	}
	if command == "doctor" || *rescan || *download {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		return dependencyCLI(ctx, c, manager, command == "doctor", *download)
	}

	palette, themeErr := theme.Load(c.ThemeFile)
	opts := tui.Options{
		Settings: c, Styles: palette.Styles(), Manager: &manager,
		Language: *language, Version: version, ThemeErr: themeErr,
	}
	if command == "setup" {
		opts.SetupOnly = true
		return tui.Run(opts)
	}
	if *check {
		checkErr := themeErr
		for _, dir := range c.WorkingDirs {
			if err := filesystem.CheckDirectory(dir); err != nil {
				checkErr = errors.Join(checkErr, fmt.Errorf("working directory %s: %w", dir, err))
			}
		}
		if checkErr != nil {
			return checkErr
		}
	}

	opts.Index, err = scanner.Open(context.Background(), c.DatabaseFile)
	if err != nil {
		return fmt.Errorf("open SQLite database %s: %w", c.DatabaseFile, err)
	}
	defer opts.Index.Close()
	if *check {
		fmt.Printf("Runtime ready. Config %s, SQLite %s\n", path, c.DatabaseFile)
		return nil
	}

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
