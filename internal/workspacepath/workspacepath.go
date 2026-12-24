package workspacepath

import (
	"regexp"
	"strings"
)

const (
	Prefix = "/w/"

	maxSlugBytes = 63
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func ValidSlug(slug string) bool {
	return len(slug) <= maxSlugBytes && slugPattern.MatchString(slug)
}

func Base(slug string) string {
	return Prefix + slug
}

func Parse(escaped string) (slug, rest string, ok bool) {
	after, found := strings.CutPrefix(escaped, Prefix)
	if !found {
		return "", "", false
	}
	slug, tail, more := strings.Cut(after, "/")
	if !ValidSlug(slug) {
		return "", "", false
	}
	if !more {
		return slug, "/", true
	}
	return slug, "/" + tail, true
}
