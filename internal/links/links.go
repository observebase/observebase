package links

import (
	"net/url"
	"strings"
)

const (
	maxSlugLength = 60
	historyPath   = "versions"
)

func Slug(title string) string {
	var b strings.Builder
	pendingDash := false
	for i := 0; i < len(title); i++ {
		c := title[i]
		switch {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9':
		case 'A' <= c && c <= 'Z':
			c += 'a' - 'A'
		default:
			pendingDash = b.Len() > 0
			continue
		}
		if pendingDash {
			b.WriteByte('-')
			pendingDash = false
		}
		b.WriteByte(c)
	}
	slug := b.String()
	if len(slug) > maxSlugLength {
		slug = strings.TrimRight(slug[:maxSlugLength], "-")
	}
	if slug == historyPath {
		return ""
	}
	return slug
}

func Dashboard(base *url.URL, id, title string) string {
	if slug := Slug(title); slug != "" {
		return join(base, "d", id, slug)
	}
	return join(base, "d", id)
}

func Observation(base *url.URL, id string) string {
	return join(base, "o", id)
}

func ActionRequest(base *url.URL, id string) string {
	return join(base, "action-requests", id)
}

func Alert(base *url.URL, id string) string {
	return join(base, "alerts", id)
}

func Proposal(base *url.URL, id string) string {
	return join(base, "proposals", id)
}

func Knowledge(base *url.URL, id string) string {
	return join(base, "knowledge", id)
}

func Chat(base *url.URL, requestID string) string {
	return join(base, "c", requestID)
}

func Logs(base *url.URL, datasourceUID string, query url.Values) string {
	return withQuery(join(base, "logs", datasourceUID), query)
}

func Traces(base *url.URL, datasourceUID string, query url.Values) string {
	return withQuery(join(base, "traces", datasourceUID), query)
}

func Metrics(base *url.URL, datasourceUID string, query url.Values) string {
	return withQuery(join(base, "explore", "metrics", datasourceUID), query)
}

func Public(base *url.URL, token string) string {
	return join(base, "p", token)
}

func RCA(base *url.URL, token string) string {
	return join(base, "rca", token)
}

func withQuery(address string, query url.Values) string {
	if len(query) == 0 {
		return address
	}
	return address + "?" + query.Encode()
}

func join(base *url.URL, segments ...string) string {
	escaped := make([]string, len(segments))
	for i, s := range segments {
		escaped[i] = url.PathEscape(s)
	}
	if base == nil {
		return "/" + strings.Join(escaped, "/")
	}
	return base.JoinPath(escaped...).String() //nolint:gosec // every segment is escaped above
}
