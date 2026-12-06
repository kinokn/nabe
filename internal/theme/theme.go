package theme

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"regexp"

	"github.com/charmbracelet/lipgloss"
)

//go:embed mocha.json
var mocha []byte

type Palette struct {
	Background lipgloss.Color `json:"background"`
	Surface    lipgloss.Color `json:"surface"`
	Text       lipgloss.Color `json:"text"`
	Secondary  lipgloss.Color `json:"secondary"`
	Muted      lipgloss.Color `json:"muted"`
	Border     lipgloss.Color `json:"border"`
	Accent     lipgloss.Color `json:"accent"`
	Focus      lipgloss.Color `json:"focus"`
	Success    lipgloss.Color `json:"success"`
	Pending    lipgloss.Color `json:"pending"`
	Warning    lipgloss.Color `json:"warning"`
	Error      lipgloss.Color `json:"error"`
}

type Styles struct {
	Colors    Palette
	Body      lipgloss.Style
	Secondary lipgloss.Style
	Muted     lipgloss.Style
	Accent    lipgloss.Style
	Selected  lipgloss.Style
}

func (p Palette) Styles() Styles {
	return Styles{
		Colors:    p,
		Body:      lipgloss.NewStyle().Foreground(p.Text).Background(p.Background),
		Secondary: lipgloss.NewStyle().Foreground(p.Secondary),
		Muted:     lipgloss.NewStyle().Foreground(p.Muted),
		Accent:    lipgloss.NewStyle().Foreground(p.Accent).Bold(true),
		Selected:  lipgloss.NewStyle().Foreground(p.Focus).Background(p.Surface).Bold(true),
	}
}

func Default() Palette {
	var palette Palette
	if err := json.Unmarshal(mocha, &palette); err != nil {
		panic(err)
	}
	return palette
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func Load(path string) (Palette, error) {
	defaults := Default()
	if path == "" {
		return defaults, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return defaults, err
	}
	var overrides map[string]string
	if err := json.Unmarshal(data, &overrides); err != nil || overrides == nil {
		return defaults, fmt.Errorf("%s: expected a JSON object of color overrides", path)
	}
	for key, hex := range overrides {
		if !hexColor.MatchString(hex) {
			return defaults, fmt.Errorf("%s: %s needs a #RRGGBB color", path, key)
		}
	}
	palette := defaults
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&palette); err != nil {
		return defaults, fmt.Errorf("%s: %w", path, err)
	}
	return palette, nil
}
