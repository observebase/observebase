package tools

import (
	"log/slog"
	"strings"

	"github.com/observebase/observebase/internal/logattrs"
)

func handlerFailed(name string, err error) Result {
	return toolError(FailureToolFailed, name+" failed: "+safeText(err))
}

func safeText(err error) string {
	var parts []string
	for _, a := range logattrs.Safe(err) {
		attr, ok := a.(slog.Attr)
		if !ok || attr.Key == "error_type" {
			continue
		}
		parts = append(parts, attr.Key+" "+attr.Value.String())
	}
	if len(parts) == 0 {
		return datasourceSilent
	}
	return strings.Join(parts, ", ")
}
