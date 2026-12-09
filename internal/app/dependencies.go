package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/tui"
)

func missingDependencies(report deps.Report) error {
	if count := report.Missing(); count > 0 {
		return fmt.Errorf("%d dependencies unavailable; run nabe setup", count)
	}
	return nil
}

func printDependencies(report deps.Report) {
	for _, name := range deps.Names {
		status := report[name]
		label := "missing"
		if status.Ready {
			label = "compatible"
		} else if status.Path != "" {
			label = "incompatible"
		}
		fmt.Printf("%-15s %-13s %s %s\n", name, label, status.Version, status.Path)
		for _, issue := range status.Issues {
			fmt.Println("  ", issue)
		}
	}
}

func dependencyCLI(ctx context.Context, c config.Settings, manager deps.Manager, report deps.Report, checkErr error, doctor, download bool) error {
	if download && report.Missing() > 0 {
		assets := deps.MissingAssets(report)
		if len(assets) == 0 {
			return errors.New("no locked downloads for this platform; use nabe setup --manual")
		}
		fmt.Println("Target", manager.Bin)
		for _, asset := range assets {
			fmt.Printf("%s %s · %s · %s\n", asset.Name, asset.Version, tui.FormatSize(asset.Bytes), asset.Source)
		}
		var last deps.Progress
		err := manager.Install(ctx, assets, func(p deps.Progress) {
			if p.Stage != last.Stage || p.Name != last.Name || (p.Total > 0 && p.Done == p.Total) {
				fmt.Fprintf(os.Stderr, "%s %s %d/%d\n", p.Stage, p.Name, p.Done, p.Total)
			}
			last = p
		})
		if err != nil {
			return err
		}
		report, checkErr = manager.Check(ctx)
	}
	if doctor {
		fmt.Println("Platform", runtime.GOOS+"/"+runtime.GOARCH)
		fmt.Println("Application", manager.Base)
		fmt.Println("Tools", manager.Bin)
		fmt.Println("Search configuration", manager.SearchFile)
		fmt.Println("Database", c.DatabaseFile)
		for _, dir := range c.WorkingDirs {
			fmt.Println("Working directory", dir, environmentStatus(filesystem.CheckDirectory(dir)))
		}
	}
	printDependencies(report)
	if doctor {
		for _, codec := range media.VideoCodecs() {
			if report[deps.FFmpeg].Ready {
				err := deps.Hardware(ctx, manager.Temp, report[deps.FFmpeg].Path, codec)
				fmt.Println(deps.NVENCEncoder(codec), environmentStatus(err))
			} else {
				fmt.Println(deps.NVENCEncoder(codec), "unavailable (compatible FFmpeg required)")
			}
		}
	}
	return errors.Join(checkErr, missingDependencies(report))
}

func environmentStatus(err error) string {
	if err == nil {
		return "ready"
	}
	return err.Error()
}

func printManual(manager deps.Manager) error {
	assets := deps.Assets()
	if len(assets) == 0 {
		fmt.Printf("No locked downloads for %s/%s. Install compatible tools in %s or add a search path in nabe setup.\n",
			runtime.GOOS, runtime.GOARCH, manager.Bin)
		return nil
	}
	for _, asset := range assets {
		fmt.Printf("# %s %s · %s · %s\n# %s\n", asset.Name, asset.Version, asset.License, tui.FormatSize(asset.Bytes), asset.Source)
		for _, command := range asset.ManualCommands(manager.Bin) {
			fmt.Println(command)
		}
		fmt.Println()
	}
	fmt.Println("# Verify locally with nabe setup --rescan using the same --app-root and --config options.")
	return nil
}
