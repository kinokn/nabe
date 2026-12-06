package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

//go:embed *.json
var resources embed.FS

var catalogs = readCatalogs()

func readCatalogs() map[string]map[string]string {
	files, err := fs.Glob(resources, "*.json")
	if err != nil {
		panic(err)
	}
	catalogs := make(map[string]map[string]string, len(files))
	for _, name := range files {
		data, err := resources.ReadFile(name)
		if err != nil {
			panic(err)
		}
		var catalog map[string]string
		if err := json.Unmarshal(data, &catalog); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}
		catalogs[strings.TrimSuffix(name, filepath.Ext(name))] = catalog
	}
	return catalogs
}

func Text(language, key string, args ...any) string {
	if key == "" {
		return ""
	}
	message := catalogs[language][key]
	if message == "" {
		message = catalogs["en"][key]
		if message == "" {
			return key
		}
	}
	if len(args) == 0 {
		return message
	}
	return fmt.Sprintf(message, args...)
}
