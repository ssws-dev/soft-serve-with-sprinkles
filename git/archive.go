package git

import (
	"fmt"
	"io"
)

// ArchiveFormats are the archive formats git compresses natively, mapped to
// their MIME types.
var ArchiveFormats = map[string]string{
	"tar.gz": "application/gzip",
	"zip":    "application/zip",
}

// WriteArchive streams a `git archive` of treeish to w. Pass a resolved SHA
// as treeish — resolving the ref first keeps error handling ahead of the
// first written byte (and rules out option injection from ref names).
func (r *Repository) WriteArchive(w io.Writer, format, treeish string) error {
	if _, ok := ArchiveFormats[format]; !ok {
		return fmt.Errorf("unsupported archive format: %q", format)
	}
	return NewCommand("archive", "--format="+format, treeish).
		RunInDirPipeline(w, io.Discard, r.Path)
}
