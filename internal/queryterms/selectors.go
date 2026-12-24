package queryterms

import (
	"slices"
	"strings"
)

func SelectorTerms(text string) (pairs, services []string) {
	if !strings.Contains(text, "{") {
		text = "{" + text + "}"
	}
	for _, group := range braceGroups(text) {
		for _, m := range scanMatchers(text, group.start) {
			if m.op != "=" || m.name == "" || m.value == "" {
				continue
			}
			pairs = append(pairs, m.name+"="+m.value)
			if slices.Contains(serviceKeys, m.name) {
				services = append(services, m.value)
			}
		}
	}
	return pairs, services
}
