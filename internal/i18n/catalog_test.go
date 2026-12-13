package i18n

import "testing"

func TestCatalogsHaveMatchingKeys(t *testing.T) {
	english, chinese := catalogs["en"], catalogs["zh"]
	if len(english) == 0 || len(english) != len(chinese) {
		t.Fatalf("catalog sizes: en %d, zh %d", len(english), len(chinese))
	}
	for key, message := range english {
		if message == "" || chinese[key] == "" {
			t.Errorf("missing translation for %q", key)
		}
	}
	if got := Text("unavailable", "paths.workspace"); got != "Workspace" {
		t.Errorf("fallback is %q", got)
	}
	if got := Text("zh", "status.short", 2, 3, 1, "5 B"); got != "2/3 · 已选 1 · 5 B" {
		t.Errorf("format translation: %q", got)
	}
}
