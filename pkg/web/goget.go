package web

import (
	"net/http"
	"net/url"
	"path"
	"strings"
	"text/template"

	"charm.land/log/v2"
	"github.com/charmbracelet/soft-serve/pkg/access"
	"github.com/charmbracelet/soft-serve/pkg/backend"
	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/proto"
	"github.com/charmbracelet/soft-serve/pkg/utils"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var goGetCounter = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "soft_serve",
	Subsystem: "http",
	Name:      "go_get_total",
	Help:      "The total number of go get requests",
}, []string{"repo"})

var repoIndexHTMLTpl = template.Must(template.New("index").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
    <meta http-equiv="Content-Type" content="text/html; charset=utf-8"/>
    <meta http-equiv="refresh" content="0; url=https://godoc.org/{{ .ImportRoot }}/{{.Import}}">
    <meta name="go-import" content="{{ .ImportRoot }}/{{ .Import }} git {{ .CloneBase }}/{{ .Repo }}.git">
</head>
<body>
Redirecting to docs at <a href="https://godoc.org/{{ .ImportRoot }}/{{ .Import }}">godoc.org/{{ .ImportRoot }}/{{ .Import }}</a>...
</body>
</html>
`))

// GoGetHandler handles go get requests.
func GoGetHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := config.FromContext(ctx)
	be := backend.FromContext(ctx)
	logger := log.FromContext(ctx)
	repo := mux.Vars(r)["repo"]

	// Handle go get requests.
	//
	// Walk up the path to the closest repository the caller can read, or
	// return a 404 if there is none.
	//
	// https://golang.org/cmd/go/#hdr-Remote_import_paths
	// https://go.dev/ref/mod#vcs-branch
	if r.URL.Query().Get("go-get") == "1" {
		importRoot, err := url.Parse(cfg.HTTP.PublicURL)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		root, cloneBase := importRoot.Host, cfg.HTTP.PublicURL

		// On a white-labeled host the module lives under that host's name,
		// not the instance's: `go get tenant.example/...` only accepts an
		// answer whose import prefix starts with the host it asked. The
		// host comes from the tenant's configured list (the request matched
		// it), never raw from the Host header.
		tenant := tenantFromContext(ctx)
		if tenant != nil {
			root = config.NormalizeHost(r.Host)
			cloneBase = importRoot.Scheme + "://" + root
		}

		// Find the closest repository the caller can read; skip the rest.
		// On a white-labeled host, repositories outside the tenant's prefix
		// are skipped like any other the caller cannot read.
		user := proto.UserFromContext(ctx)
		readable := func(name string) bool {
			if name == "" {
				return false
			}
			_, err := be.Repository(ctx, name)
			return err == nil && tenantAllows(r, name) && be.AccessLevelForUser(ctx, name, user) >= access.ReadOnlyAccess
		}

		// The import path is the repository's full name, as on the bare
		// instance.
		name, found := closestRepo(repo, readable)
		importPath := name

		// A tenant host also answers without its prefix: with the prefix
		// "acme/", tenant.example/widget is the repository acme/widget.
		// The full name wins when both spellings name a repository.
		if !found && tenant != nil {
			if short := utils.SanitizeRepo(repo); short != "" {
				if name, found = closestRepo(tenant.Prefix+short, readable); found {
					importPath = strings.TrimPrefix(name, tenant.Prefix)
				}
			}
		}

		if !found {
			renderNotFound(w, r)
			return
		}
		repo = name

		if err := repoIndexHTMLTpl.Execute(w, struct {
			Repo       string
			Import     string
			CloneBase  string
			ImportRoot string
		}{
			Repo:       name,
			Import:     importPath,
			CloneBase:  cloneBase,
			ImportRoot: root,
		}); err != nil {
			logger.Error("failed to render go get template", "err", err)
			renderInternalServerError(w, r)
			return
		}

		goGetCounter.WithLabelValues(repo).Inc()
		return
	}

	renderNotFound(w, r)
}

// closestRepo walks up from name to the nearest path that ok accepts and
// returns it in canonical form. Each step is canonical, so the lookup, the
// access check and the tenant check all judge the same spelling.
func closestRepo(name string, ok func(string) bool) (string, bool) {
	for {
		if c := utils.SanitizeRepo(name); ok(c) {
			return c, true
		}
		if name == "" || name == "." || name == "/" {
			return "", false
		}
		if parent := utils.SanitizeRepo(path.Dir(name)); parent != name {
			name = parent
		} else {
			name = ""
		}
	}
}
