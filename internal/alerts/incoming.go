package alerts

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxPairs         = 64
	maxNameRunes     = 200
	maxLabelRunes    = 500
	maxTextRunes     = 2000
	maxTitleRunes    = 200
	maxSeverityRunes = 40
	maxURLBytes      = 2048
	maxClockSkew     = 5 * time.Minute
)

type Incoming struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     string            `json:"startsAt"`
	EndsAt       string            `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
}

type report struct {
	fingerprint string
	title       string
	summary     string
	severity    string
	service     string
	labels      map[string]string
	annotations map[string]string
	url         string
	resolved    bool
	dated       bool
	startedAt   time.Time
	endedAt     time.Time
}

func readReport(in Incoming, now time.Time) (report, bool) {
	status := cmp.Or(strings.ToLower(in.Status), StateFiring)
	if len(in.Labels) == 0 || !slices.Contains(States, status) {
		return report{}, false
	}
	labels, annotations := pairs(in.Labels, maxLabelRunes), pairs(in.Annotations, maxTextRunes)
	r := report{
		fingerprint: fingerprintOf(in.Labels),
		title:       titleOf(labels, annotations),
		summary:     cmp.Or(annotations["summary"], annotations["description"], annotations["message"]),
		severity:    shorten(oneLine(strings.ToLower(labels["severity"])), maxSeverityRunes),
		service:     shorten(oneLine(cmp.Or(labels["service"], labels["service_name"], labels["job"])), maxNameRunes),
		labels:      labels,
		annotations: annotations,
		url:         webAddress(in.GeneratorURL),
		resolved:    status == StateResolved,
	}
	r.startedAt, r.dated = timeOf(in.StartsAt, now)
	r.endedAt, _ = timeOf(in.EndsAt, now)
	return r, true
}

func fingerprintOf(labels map[string]string) string {
	raw, _ := json.Marshal(labels)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func timeOf(raw string, now time.Time) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil || t.Before(time.Unix(0, 0)) || t.After(now.Add(maxClockSkew)) {
		return now.UTC().Truncate(time.Microsecond), false
	}
	return t.UTC().Truncate(time.Microsecond), true
}

func webAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || len(raw) > maxURLBytes {
		return ""
	}
	return u.String()
}

func pairs(in map[string]string, runes int) map[string]string {
	names := make([]string, 0, len(in))
	for name := range in {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(rankOf(a), rankOf(b)), cmp.Compare(a, b))
	})
	out := map[string]string{}
	for _, name := range names[:min(len(names), maxPairs)] {
		if key := shorten(oneLine(printable(name)), maxNameRunes); key != "" && !taken(out, key) {
			out[key] = strings.TrimSpace(shorten(printable(in[name]), runes))
		}
	}
	return out
}

func taken(in map[string]string, key string) bool {
	_, ok := in[key]
	return ok
}

var readNames = []string{"alertname", "severity", "service", "service_name", "job", "title", "summary", "description", "message"}

func rankOf(name string) int {
	if i := slices.Index(readNames, name); i >= 0 {
		return i
	}
	return len(readNames)
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func shorten(s string, runes int) string {
	if utf8.RuneCountInString(s) <= runes {
		return s
	}
	return string([]rune(s)[:runes-1]) + "…"
}
