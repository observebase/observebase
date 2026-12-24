package config

import (
	"regexp"
	"strconv"
	"strings"
)

func SettingKeys() map[string]string {
	keys := make(map[string]string, len(settings))
	for _, s := range settings {
		keys[s.env] = s.key()
	}
	return keys
}

func SecretSettings() []string {
	var names []string
	for _, s := range settings {
		if s.secret {
			names = append(names, s.env)
		}
	}
	return names
}

func SettingsFileText(vars map[string]string) string {
	var top, sections strings.Builder
	written := map[string]bool{}
	for _, s := range settings {
		if s.section == "" {
			if v, ok := vars[s.env]; ok {
				top.WriteString(s.key() + ": " + yamlValue(s.kind, v) + "\n")
			}
			continue
		}
		if written[s.section] {
			continue
		}
		written[s.section] = true
		sections.WriteString(s.section + ":\n")
		for _, in := range settings {
			if v, ok := vars[in.env]; ok && in.section == s.section {
				sections.WriteString("  " + strings.TrimPrefix(in.key(), in.section+".") + ": " + yamlValue(in.kind, v) + "\n")
			}
		}
	}
	return top.String() + sections.String()
}

func yamlValue(kind settingKind, v string) string {
	switch kind {
	case onOffSetting, wholeSetting, decimalSetting:
		return v
	case listSetting:
		var entries []string
		for entry := range strings.SplitSeq(v, ",") {
			if entry = strings.TrimSpace(entry); entry != "" {
				entries = append(entries, strconv.Quote(entry))
			}
		}
		return "[" + strings.Join(entries, ", ") + "]"
	default:
		return strconv.Quote(v)
	}
}

var commentedKey = regexp.MustCompile(`(?m)^(\s*)# ([a-z][A-Za-z0-9]*:( |$))`)

func KeysOfExample(example []byte) (map[string]bool, error) {
	file, err := parseSettingsFile("example", commentedKey.ReplaceAll(example, []byte("$1$2")))
	keys := map[string]bool{}
	for name := range file.values {
		keys[name] = true
	}
	return keys, err
}
