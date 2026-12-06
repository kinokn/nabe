package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
)

func checkDependencies(ctx context.Context, manager deps.Manager) (deps.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return manager.Check(ctx)
}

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
			fmt.Printf("%s %s · %s · %s\n", asset.Name, asset.Version, size(asset.Bytes), asset.Source)
		}
		var last deps.Progress
		err := installDependencies(ctx, c, manager, assets, func(p deps.Progress) {
			if p.Stage != last.Stage || p.Name != last.Name || (p.Total > 0 && p.Done == p.Total) {
				fmt.Fprintf(os.Stderr, "%s %s %d/%d\n", p.Stage, p.Name, p.Done, p.Total)
			}
			last = p
		})
		if err != nil {
			return err
		}
		report, checkErr = checkDependencies(ctx, manager)
	}
	if doctor {
		fmt.Println("Platform", runtime.GOOS+"/"+runtime.GOARCH)
		fmt.Println("Application", manager.Base)
		fmt.Println("Tools", manager.Bin)
		fmt.Println("Search configuration", manager.SearchFile)
		fmt.Println("Database", c.DatabaseFile)
		fmt.Println("Media environment", environmentStatus(checkMedia(c, c.Initial)))
	}
	printDependencies(report)
	if doctor {
		for _, codec := range deps.VideoCodecs() {
			if report[deps.FFmpeg].Ready {
				err := deps.Hardware(ctx, manager.Temp, report[deps.FFmpeg].Path, codec)
				fmt.Println(codec.Encoder(), environmentStatus(err))
			} else {
				fmt.Println(codec.Encoder(), "unavailable (compatible FFmpeg required)")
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
		fmt.Printf("# %s %s · %s · %s\n# %s\n", asset.Name, asset.Version, asset.License, size(asset.Bytes), asset.Source)
		for _, command := range asset.ManualCommands(manager.Bin) {
			fmt.Println(command)
		}
		fmt.Println()
	}
	fmt.Println("# Verify locally with nabe setup --rescan using the same --app-root and --config options.")
	return nil
}

func installDependencies(ctx context.Context, c config.Settings, manager deps.Manager, assets []deps.Asset, progress func(deps.Progress)) error {
	lock, err := lockBatch(c)
	if err != nil {
		return err
	}
	defer lock.Close()
	return manager.Install(ctx, assets, progress)
}

func (m *model) confirmEncoding(requests []encodeRequest) bool {
	if !m.canEncode(requests) {
		return false
	}
	for i := range requests {
		if requests[i].codec == "" {
			requests[i].codec = m.codec
		}
	}
	m.confirm = requests
	return true
}

func (m *model) canEncode(requests []encodeRequest) bool {
	for _, request := range requests {
		var file *recording
		if node := m.index[request.path]; node != nil {
			file = node.file
		}
		if name := m.encodeBlocker(file); name != "" {
			m.notify("status.dependencies_encode", name)
			return false
		}
	}
	return true
}

func (m *model) encodeBlocker(file *recording) string {
	if m.dependencyManager == nil {
		return ""
	}
	for _, name := range []string{deps.FFmpeg, deps.FFprobe} {
		if !m.dependencies[name].Ready {
			return name
		}
	}
	if !m.dependencies[deps.Danmaku].Ready && (file == nil || !file.NoXML) {
		return deps.Danmaku
	}
	return ""
}

func (m *model) availablePaths(paths []string) []string {
	if m.dependencyManager == nil || m.dependencies.Missing() == 0 {
		return paths
	}
	var available []string
	for _, path := range paths {
		if node := m.index[path]; node != nil && m.encodeBlocker(node.file) == "" {
			available = append(available, path)
		}
	}
	return available
}
