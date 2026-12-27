package runner

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// A preview is a site a workflow built and uploaded as the artifact named
// "preview" (actions/upload-artifact v4, which act stores as preview.zip).
// The runner serves the files in it as pages, at
//
//	/preview/{repo}/{run}/{grant}/…
//
// Unlike every other artifact, a preview is rendered: that is its point. Two
// things keep that from reaching anything else the runner holds.
//
//   - The grant is part of the path, not a cookie. A preview grant
//     (cigrant.PreviewScope) opens that one run's preview and nothing else,
//     and because it sits in the path the site's own relative links carry it
//     along. Whoever has the address has the preview until the grant runs
//     out, so the address is also what one sends to somebody else.
//   - Every response carries a sandbox policy without allow-same-origin, so
//     the pages run in an origin of their own: their scripts cannot read the
//     run pages, and the run cookies (Path=/runs) are not theirs to send.
const (
	previewArtifact = "preview.zip"
	// previewFileLimit bounds one file read out of the archive.
	previewFileLimit = 64 << 20
	previewSandbox   = "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads"
)

// HasPreview reports whether a run's workflows uploaded a preview.
func (r *Runner) HasPreview(runID string) bool {
	_, ok := r.ArtifactPath(runID, previewArtifact)
	return ok
}

// previewFile finds the file a request path names in the archive: the file
// itself, or index.html for a directory. redirect is true when the path
// names a directory without its trailing slash.
func previewFile(zr *zip.Reader, name string) (f *zip.File, redirect bool) {
	dir := name == "" || strings.HasSuffix(name, "/")
	clean := strings.TrimPrefix(path.Clean("/"+name), "/")
	want := clean
	if dir {
		want = path.Join(clean, "index.html")
	}
	var index *zip.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || !fs.ValidPath(zf.Name) {
			continue
		}
		if zf.Name == want {
			return zf, false
		}
		if !dir && zf.Name == path.Join(clean, "index.html") {
			index = zf
		}
	}
	return nil, index != nil
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("repo") + "/" + r.PathValue("run")
	// One answer for a run that is not there, a run with no preview, and a
	// grant that does not open it.
	if _, ok := s.Runner.RunScope(runID); !ok || s.Access == nil {
		http.NotFound(w, r)
		return
	}
	if !s.Access.Public {
		now := s.Access.now()
		if _, ok := cigrant.Verify(s.Access.Secret, cigrant.PreviewScope(runID), r.PathValue("grant"), now); !ok {
			http.NotFound(w, r)
			return
		}
	}
	archive, ok := s.Runner.ArtifactPath(runID, previewArtifact)
	if !ok {
		http.NotFound(w, r)
		return
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer zr.Close() //nolint:errcheck

	h := w.Header()
	h.Set("Content-Security-Policy", previewSandbox)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Cache-Control", "private, max-age=60")
	// The pages are in an origin of their own, so their module scripts,
	// fonts and fetches of their own files are cross-origin requests.
	h.Set("Access-Control-Allow-Origin", "*")

	name := r.PathValue("path")
	status := http.StatusOK
	zf, redirect := previewFile(&zr.Reader, name)
	if redirect {
		http.Redirect(w, r, path.Base(strings.TrimSuffix(name, "/"))+"/", http.StatusMovedPermanently)
		return
	}
	if zf == nil {
		// A site's own "not found" page, when it has one.
		if zf, _ = previewFile(&zr.Reader, "404.html"); zf == nil {
			http.NotFound(w, r)
			return
		}
		status = http.StatusNotFound
	}
	if zf.UncompressedSize64 > previewFileLimit {
		http.Error(w, "file too large for a preview", http.StatusRequestEntityTooLarge)
		return
	}
	rc, err := zf.Open()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close() //nolint:errcheck
	data, err := io.ReadAll(io.LimitReader(rc, previewFileLimit+1))
	if err != nil || len(data) > previewFileLimit {
		http.Error(w, "file could not be read", http.StatusInternalServerError)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(zf.Name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h.Set("Content-Type", ctype)
	if status != http.StatusOK {
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			w.Write(data) //nolint:errcheck
		}
		return
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// handlePreviewRoot sends the address without its trailing slash to the one
// with it, so the site's relative links resolve below the grant.
func (s *Server) handlePreviewRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
}
