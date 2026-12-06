package main

import (
	"os"

	"nabe/internal/app"
)

var (
	version  = "dev"
	commit   = "unknown"
	platform = ""
)

func main() {
	os.Exit(app.Run(os.Args[1:], app.BuildInfo{Version: version, Commit: commit, Platform: platform}))
}
