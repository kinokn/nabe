package i18n

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed en.json
var english []byte

//go:embed zh.json
var chinese []byte

var catalogs = map[string]map[string]string{
	"en": decode(english),
	"zh": decode(chinese),
}

func decode(data []byte) map[string]string {
	var messages map[string]string
	if err := json.Unmarshal(data, &messages); err != nil {
		panic(err)
	}
	return messages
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
