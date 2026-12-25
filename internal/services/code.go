package services

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	MaxChangedPaths  = 500
	maxPathRunes     = 1000
	maxLinkedToARepo = 200
)

var (
	shortSSHAddress = regexp.MustCompile(`^[^/@\s]+@([^/:\s]+):(.+)$`)
	folderOfALink   = regexp.MustCompile(`^(?:-/)?(?:tree|blob|src/branch|src/commit|src/tag|src)/[^/]+(?:/(.*))?$`)
	insideARepo     = regexp.MustCompile(`/(?:-|tree|blob|src/branch|src/commit|src/tag)/.*$`)
)

type CodeMatch struct {
	Service Service
	Paths   []string
}

type CodeMatches struct {
	Matches   []CodeMatch
	Unmatched []string
	Truncated bool
}

func (d *Directory) OfCode(ctx context.Context, repository string, changed []string) (CodeMatches, error) {
	repo, ok := repositoryOf(repository)
	if !ok {
		return CodeMatches{}, invalid("repository must be the web address of a repository, such as https://git.example.com/acme/shop")
	}
	paths, err := changedPaths(changed)
	if err != nil {
		return CodeMatches{}, err
	}
	linked, err := d.read(ctx, dbsqlc.ListServicesParams{Datasources: d.readable(ctx), Linked: linkText(repo), RowLimit: maxLinkedToARepo + 1})
	if err != nil {
		return CodeMatches{}, err
	}
	out := CodeMatches{Matches: []CodeMatch{}, Truncated: len(linked) > maxLinkedToARepo}
	claimed := map[string]bool{}
	for _, s := range linked[:min(len(linked), maxLinkedToARepo)] {
		var own []string
		for _, p := range paths {
			if slices.ContainsFunc(s.Links, func(l Link) bool { return l.holds(repo, p) }) {
				own = append(own, p)
				claimed[p] = true
			}
		}
		if len(own) > 0 {
			out.Matches = append(out.Matches, CodeMatch{Service: s, Paths: own})
		}
	}
	out.Unmatched = slices.DeleteFunc(paths, func(p string) bool { return claimed[p] })
	return out, nil
}

func changedPaths(changed []string) ([]string, error) {
	if len(changed) == 0 || len(changed) > MaxChangedPaths {
		return nil, invalid("give from 1 to %d changed paths; for a larger change, give its folders", MaxChangedPaths)
	}
	out := make([]string, 0, len(changed))
	for _, p := range changed {
		clean := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(p)), "/")
		if clean == "" || len([]rune(clean)) > maxPathRunes {
			return nil, invalid("a changed path must be a path inside the repository of at most %d characters", maxPathRunes)
		}
		out = append(out, clean)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func repositoryOf(address string) (string, bool) {
	address = strings.TrimSpace(address)
	if m := shortSSHAddress.FindStringSubmatch(address); m != nil {
		address = "ssh://" + m[1] + "/" + m[2]
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	inside := strings.TrimSuffix(insideARepo.ReplaceAllString(strings.Trim(u.Path, "/"), ""), ".git")
	if inside == "" {
		return "", false
	}
	return strings.ToLower(u.Hostname() + "/" + inside), true
}

func linkText(repo string) string {
	return "/" + strings.ToLower(url.PathEscape(path.Base(repo)))
}

func (l Link) holds(repo, changed string) bool {
	u, err := url.Parse(l.URL)
	if err != nil {
		return false
	}
	at := u.Hostname() + "/" + strings.Trim(u.Path, "/")
	if len(at) < len(repo) || !strings.EqualFold(at[:len(repo)], repo) {
		return false
	}
	rest := strings.TrimPrefix(at[len(repo):], ".git")
	if rest == "" {
		return true
	}
	m := folderOfALink.FindStringSubmatch(strings.TrimPrefix(rest, "/"))
	if m == nil || rest[0] != '/' {
		return false
	}
	return m[1] == "" || changed == m[1] || strings.HasPrefix(changed, m[1]+"/") || strings.HasPrefix(m[1], changed+"/")
}
