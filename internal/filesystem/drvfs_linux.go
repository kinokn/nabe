package filesystem

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

func moveOnDrvFS(from, to string, verified Stamp, expectedMount Mounts) error {
	dir := filepath.Dir(from)
	if !filepath.IsAbs(dir) || dir != filepath.Dir(to) {
		return errors.New("DrvFS publishing requires staging in the destination directory")
	}
	for _, path := range []string{from, to} {
		if strings.ContainsAny(filepath.Base(path), `\:*?"<>|`) {
			return fmt.Errorf("file name cannot be used for a Windows move: %s", path)
		}
	}
	windowsDir, err := exec.Command("wslpath", "-w", dir).Output()
	if err != nil {
		return fmt.Errorf("translate DrvFS output directory: %w", err)
	}
	translated := strings.TrimRight(string(windowsDir), "\r\n")
	if !strings.HasPrefix(translated, `\\`) && (len(translated) < 3 || translated[1:3] != `:\`) {
		return fmt.Errorf("DrvFS output directory has no absolute Windows path: %s", dir)
	}
	current, err := InspectMounts(dir)
	if err != nil {
		return err
	}
	if current != expectedMount {
		return errors.New("output filesystem changed before publishing")
	}
	if stamp, err := ReadStamp(from); err != nil || stamp != verified {
		return errors.Join(err, ErrFileChanged)
	}
	prefix := strings.TrimRight(translated, `\`) + `\`
	encode := func(path string) string {
		return base64.StdEncoding.EncodeToString([]byte(prefix + filepath.Base(path)))
	}
	// Pass paths as data so PowerShell never interprets characters from a file name.
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
function Decode($value) { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($value)) }
try {
    [IO.File]::Move((Decode '%s'), (Decode '%s'))
} catch {
    $cause = $_.Exception.GetBaseException()
    $code = $cause.HResult -band 65535
    if (($cause -is [IO.IOException]) -and ($code -eq 80 -or $code -eq 183)) { exit 2 }
    [Console]::Error.WriteLine($cause.Message)
    exit 1
}`, encode(from), encode(to))
	var command []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		command = binary.LittleEndian.AppendUint16(command, unit)
	}
	output, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand",
		base64.StdEncoding.EncodeToString(command)).CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 2:
		return os.ErrExist
	case len(output) != 0:
		return fmt.Errorf("move output on DrvFS: %w (%s)", err, strings.TrimSpace(string(output)))
	default:
		return fmt.Errorf("move output on DrvFS: %w", err)
	}
}
