package theme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThemeOverrideAndInvalidColor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.json")
	for _, input := range []string{`{"focus":"#94E2D5"}`, `{"focus":"green"}`, `{"typo":"#94E2D5"}`} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		palette, err := Load(path)
		if input == `{"focus":"#94E2D5"}` {
			if err != nil || palette.Focus != "#94E2D5" || palette.Border != Default().Border {
				t.Fatalf("overlay failed: %+v %v", palette, err)
			}
		} else if err == nil || palette != Default() {
			t.Fatalf("expected a fallback for %s: %+v %v", input, palette, err)
		}
	}
}
