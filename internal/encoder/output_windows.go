package encoder

import (
	"os"
	"os/exec"
)

// Keep the handle open without delete sharing until FFmpeg exits.
func stageOutput(cmd *exec.Cmd, file *os.File) {
	cmd.Args = append(cmd.Args, "-protocol_whitelist", "file", "-y", file.Name())
}
