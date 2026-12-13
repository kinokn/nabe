package filesystem

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestDrvFSMountDetection(t *testing.T) {
	entries := parseMounts(`188 85 0:79 / /mnt/z rw,relatime - 9p Z: rw,aname=drvfs;path=Z:;symlinkroot=/mnt/,cache=0x5
189 85 0:80 / /mnt/shared rw,relatime - 9p shared rw,access=client`)
	for path, want := range map[string]bool{"/mnt/z/成片": true, "/mnt/shared/成片": false} {
		m, err := enclosingMount(path, entries)
		if err != nil || m.drvFS != want {
			t.Fatalf("mount for %s: %+v, %v", path, m, err)
		}
	}
}

func TestMoveOnDrvFS(t *testing.T) {
	dir := t.TempDir()
	mount, err := InspectMounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	commandFile := filepath.Join(dir, "command")
	t.Setenv("NABE_TEST_COMMAND", commandFile)
	t.Setenv("NABE_TEST_DIRECTORY", dir)

	from := filepath.Join(dir, ".nabe.partial.mp4")
	to := filepath.Join(dir, "录制 '$(example)'.mp4")
	for path, data := range map[string]string{
		from: "encoded video",
		filepath.Join(dir, "wslpath"): `#!/bin/sh
[ "$1" = -w ] && [ "$2" = "$NABE_TEST_DIRECTORY" ] || exit 1
printf '%s\n' 'Z:\录像'
`,
		filepath.Join(dir, "powershell.exe"): `#!/bin/sh
[ "$1" = -NoProfile ] && [ "$2" = -NonInteractive ] && [ "$3" = -EncodedCommand ] || exit 1
printf '%s' "$4" > "$NABE_TEST_COMMAND"
exit "$NABE_TEST_MOVE_RESULT"
`,
	} {
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("NABE_TEST_MOVE_RESULT", "0")
	stamp, err := ReadStamp(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := moveOnDrvFS(from, to, stamp, mount); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(commandFile)
	if err != nil {
		t.Fatal(err)
	}
	command, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil || len(command)%2 != 0 {
		t.Fatalf("invalid PowerShell command encoding: %v", err)
	}
	var units []uint16
	for i := 0; i < len(command); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(command[i:]))
	}
	script := string(utf16.Decode(units))
	for _, path := range []string{from, to} {
		arg := base64.StdEncoding.EncodeToString([]byte(`Z:\录像\` + filepath.Base(path)))
		if !strings.Contains(script, "Decode '"+arg+"'") {
			t.Fatalf("Windows path was not passed as data: %s", path)
		}
	}

	t.Setenv("NABE_TEST_MOVE_RESULT", "2")
	if err := moveOnDrvFS(from, to, stamp, mount); !errors.Is(err, os.ErrExist) {
		t.Fatalf("destination collision must be reported, got %v", err)
	}
	t.Setenv("NABE_TEST_MOVE_RESULT", "1")
	if err := moveOnDrvFS(from, to, stamp, mount); err == nil || errors.Is(err, os.ErrExist) {
		t.Fatalf("unexpected Windows move error should stop publishing, got %v", err)
	}
}
