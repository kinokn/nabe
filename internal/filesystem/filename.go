package filesystem

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ValidateFilename accepts one portable component for a generated output name.
func ValidateFilename(name string) error {
	invalid := name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, `/\<>:"|?*`) ||
		strings.TrimRight(name, " .") != name || strings.ContainsFunc(name, func(r rune) bool { return r < 32 })
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		invalid = true
	}
	if rest, ok := strings.CutPrefix(base, "COM"); ok && reservedPort(rest) {
		invalid = true
	}
	if rest, ok := strings.CutPrefix(base, "LPT"); ok && reservedPort(rest) {
		invalid = true
	}
	if invalid {
		return fmt.Errorf("invalid filename %q", name)
	}
	return nil
}

func reservedPort(value string) bool {
	return utf8.RuneCountInString(value) == 1 && strings.Contains("0123456789¹²³", value)
}

func ValidateAbsolutePath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) ||
		strings.HasPrefix(path, `\\.\`) || strings.HasPrefix(path, `\\?\`) {
		return fmt.Errorf("expected a normalized absolute path, got %q", path)
	}
	return nil
}
