package encoder

import (
	"os"
	"os/exec"
)

// Keep writing the inode we created, even if its directory entry changes.
// Unlike a pipe, FFmpeg's fd protocol permits the MP4 muxer to seek.
func stageOutput(cmd *exec.Cmd, file *os.File) {
	cmd.ExtraFiles = []*os.File{file}
	cmd.Args = append(cmd.Args, "-protocol_whitelist", "fd", "-fd", "3", "fd:")
}
