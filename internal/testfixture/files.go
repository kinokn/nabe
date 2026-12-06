// Package testfixture supplies synthetic files for integration tests.
package testfixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
)

func Workspace(t *testing.T) config.Settings {
	t.Helper()
	base := t.TempDir()
	c := config.Settings{
		Base: base, Source: filepath.Join(base, "source"), Output: filepath.Join(base, "output"),
		Codec: deps.AV1, Quality: 28, Danmaku: true, MinimumAgeSeconds: 86400, DatabaseFile: filepath.Join(base, "data", "test.db"),
	}
	if _, err := c.Layout().Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(c.Source, 0700); err != nil {
		t.Fatal(err)
	}
	return c
}

func File(t *testing.T, path, contents string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if age != 0 {
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}
