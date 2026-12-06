package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishDoesNotOverwriteUnexpectedOutput(t *testing.T) {
	dir := t.TempDir()
	tmp, final := filepath.Join(dir, "partial"), filepath.Join(dir, "final")
	for path, data := range map[string]string{tmp: "new", final: "old"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := PublishNew(tmp, final); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected a no-overwrite error, got %v", err)
	}
	if data, err := os.ReadFile(final); err != nil || string(data) != "old" {
		t.Fatalf("existing output changed: %q %v", data, err)
	}
}
