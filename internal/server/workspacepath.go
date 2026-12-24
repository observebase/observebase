package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacepath"
)

const (
	authPrefix  = apiPrefix + "/auth"
	healthzPath = "/healthz"
	readyzPath  = "/readyz"
)

var notFoundBody, _ = json.Marshal(map[string]string{"error": "not found", "code": "not_found"})

type workspacePaths struct {
	next   http.Handler
	served *workspace.Served
	multi  bool
	mounts []string
	inBase []baseMount
	files  fs.FS
}

type baseMount struct {
	path     string
	wildcard bool
}

func newWorkspacePaths(next http.Handler, opts Options, files fs.FS) *workspacePaths {
	p := &workspacePaths{next: next, served: opts.Served, multi: opts.Multi, files: files}
	for _, m := range opts.Mounts {
		static := staticPrefix(m.Path)
		if m.InWorkspace {
			p.inBase = append(p.inBase, baseMount{path: static, wildcard: static != m.Path})
		} else {
			p.mounts = append(p.mounts, static)
		}
	}
	return p
}

func staticPrefix(route string) string {
	for i, segment := range strings.Split(route, "/") {
		if strings.HasPrefix(segment, ":") || strings.HasPrefix(segment, "*") {
			return strings.Join(strings.Split(route, "/")[:i], "/")
		}
	}
	return route
}

func under(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func (p *workspacePaths) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, workspacepath.Prefix) && !strings.HasPrefix(r.URL.Path, workspacepath.Prefix) {
		p.next.ServeHTTP(w, r)
		return
	}
	slug, escapedRest, ok := workspacepath.Parse(escaped)
	base := workspacepath.Base(slug)
	if !ok || !under(r.URL.Path, base) || !cleanPath(r.URL.Path) {
		WriteNotFound(w)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, base)
	if rest == "" {
		rest = "/"
	}
	named := workspace.Name{Slug: slug, Workspace: p.lookup(slug)}
	web := p.webPath(rest)
	switch {
	case !web && !p.inWorkspace(rest):
		WriteNotFound(w)
	case web && !p.multi:
		p.leaveBase(w, r, named, rest, escapedRest)
	default:
		p.serveIn(w, r, named, rest, escapedRest)
	}
}

func (p *workspacePaths) lookup(slug string) workspace.Workspace {
	if p.served != nil {
		if w, ok := p.served.BySlug(slug); ok {
			return w
		}
	}
	return workspace.Nowhere()
}

func cleanPath(p string) bool {
	clean := path.Clean(p)
	return clean == p || clean+"/" == p
}

func (p *workspacePaths) inWorkspace(rest string) bool {
	if under(rest, apiPrefix) {
		return !under(rest, authPrefix)
	}
	for _, mount := range p.inBase {
		if rest == mount.path || mount.wildcard && under(rest, mount.path) {
			return true
		}
	}
	return false
}

func (p *workspacePaths) webPath(rest string) bool {
	if isServerPath(rest) || rest == healthzPath || rest == readyzPath {
		return false
	}
	for _, mount := range p.mounts {
		if under(rest, mount) {
			return false
		}
	}
	for _, mount := range p.inBase {
		if under(rest, mount.path) {
			return false
		}
	}
	name := strings.TrimPrefix(rest, "/")
	if under(name, strings.TrimSuffix(assetsDir, "/")) || isTopLevelFileName(name) {
		return false
	}
	return p.files == nil || !isServableFile(p.files, name)
}

func (p *workspacePaths) leaveBase(w http.ResponseWriter, r *http.Request, named workspace.Name, rest, escapedRest string) {
	if named.Workspace == workspace.Nowhere() {
		WriteNotFound(w)
		return
	}
	target := url.URL{Path: rest, RawPath: escapedRest, RawQuery: r.URL.RawQuery}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", target.String())
	w.WriteHeader(http.StatusFound)
}

func (p *workspacePaths) serveIn(w http.ResponseWriter, r *http.Request, named workspace.Name, rest, escapedRest string) {
	stripped := r.WithContext(workspace.WithNamed(r.Context(), named))
	u := *r.URL
	u.Path, u.RawPath = rest, ""
	if escapedRest != rest {
		u.RawPath = escapedRest
	}
	stripped.URL = &u
	p.next.ServeHTTP(&inBaseWriter{ResponseWriter: w, base: named.Base()}, stripped)
}

func WriteNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(notFoundBody)
}

type inBaseWriter struct {
	http.ResponseWriter
	base        string
	wroteHeader bool
}

func (w *inBaseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.rebaseLocation()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *inBaseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *inBaseWriter) rebaseLocation() {
	location := w.Header().Get("Location")
	if strings.HasPrefix(location, "/") && !strings.HasPrefix(location, "//") && !strings.HasPrefix(location, `/\`) {
		w.Header().Set("Location", w.base+location)
	}
}

func (w *inBaseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *inBaseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
