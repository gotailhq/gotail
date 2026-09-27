package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// maxTemplateBytes caps what a template may expand to. A template is a handful of
// small files; anything past this is a mistake or a zip bomb, and either way the
// command should say so rather than fill the disk.
const maxTemplateBytes = 64 << 20

// templateSource is where a project's template files come from. The built-in
// scaffold is embedded in the binary; the other three let a project start from
// its own, which is how a company keeps a house style or a set of conventions.
//
// A custom template replaces the built-in one entirely — it is the project's
// template, not a patch over ours — and may use the same placeholders.
type templateSource int

const (
	templateEmbedded templateSource = iota
	templateDir
	templateZip
	templateGitHub
)

// resolveTemplate answers the filesystem a scaffold is written from with no
// --template given: the embedded scaffold, with its wrapper directory taken off so
// its paths start where a project's own template's do.
func resolveTemplate() (fs.FS, error) { return fs.Sub(scaffold, scaffoldRoot) }

// resolveTemplateArg answers the filesystem for a --template value: a directory,
// a zip file, or a GitHub repository.
func resolveTemplateArg(value string) (fs.FS, error) {
	source, where := classifyTemplate(value)

	switch source {
	case templateGitHub:
		return fetchGitHubTemplate(where)
	case templateZip:
		return openTemplateZip(where)
	case templateDir:
		return openTemplateDir(where)
	default:
		return nil, fmt.Errorf("cannot tell what kind of template %q is", value)
	}
}

// classifyTemplate reads where the template is coming from. It looks at the shape
// of the value rather than the filesystem first, so a mistyped URL is reported as
// a URL problem instead of "no such file".
func classifyTemplate(value string) (templateSource, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return templateEmbedded, ""
	}
	if ref, ok := githubRef(trimmed); ok {
		return templateGitHub, ref
	}
	if info, err := os.Stat(trimmed); err == nil {
		if info.IsDir() {
			return templateDir, trimmed
		}
		return templateZip, trimmed
	}
	// A local path that is not there yet, but names a zip.
	if strings.HasSuffix(strings.ToLower(trimmed), ".zip") {
		return templateZip, trimmed
	}
	return templateDir, trimmed
}

// githubRef reads the GitHub forms a project might write and answers the
// owner/repo part with any ref and subdirectory kept, for splitRepoRef:
//
//	owner/repo
//	owner/repo@ref
//	github.com/owner/repo
//	https://github.com/owner/repo/tree/<ref>/<subdir>
//	git@github.com:owner/repo.git
//
// A trailing .git and a trailing slash are accepted, since both are what people
// copy out of a browser or a terminal.
func githubRef(value string) (string, bool) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(value), "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")

	switch {
	case strings.HasPrefix(trimmed, "git@github.com:"):
		trimmed = strings.TrimPrefix(trimmed, "git@github.com:")
	case strings.Contains(trimmed, "://"):
		parsed, err := url.Parse(trimmed)
		if err != nil || !strings.EqualFold(parsed.Host, "github.com") {
			return "", false
		}
		trimmed = strings.TrimPrefix(parsed.Path, "/")
		trimmed = strings.TrimSuffix(trimmed, "/")
	case strings.HasPrefix(trimmed, "github.com/"):
		trimmed = strings.TrimPrefix(trimmed, "github.com/")
	default:
		// Bare owner/repo or owner/repo@ref: a short path, not a filesystem one.
		parts := strings.Split(trimmed, "/")
		if parts[0] == "" || parts[0] == "." || parts[0] == ".." {
			return "", false
		}
		if len(parts) > 2 && parts[2] != "tree" && parts[2] != "blob" {
			return "", false
		}
	}
	if owner, repo, _, _ := splitRepoRef(trimmed); owner == "" || repo == "" {
		return "", false
	}
	return trimmed, true
}

// openTemplateDir opens a template from the filesystem.
func openTemplateDir(dir string) (fs.FS, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("reading the template: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("the template %q is not a directory", dir)
	}
	return os.DirFS(dir), nil
}

// openTemplateZip opens a template from a zip file: one the project keeps beside
// itself, or one just downloaded.
func openTemplateZip(file string) (fs.FS, error) {
	reader, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("reading the template archive %q: %w", file, err)
	}
	// The archive stays open for as long as the template is read, so a caller that
	// wants it gone has to say when to close it.
	return &closingFS{FS: reader, closers: []io.Closer{reader}}, nil
}

// fetchGitHubTemplate downloads a repository's tarball and returns it as a
// filesystem, with a subdirectory already applied when the reference names one.
//
// GitHub serves a repository as a tarball, which is one request and needs no git
// binary. The archive is unpacked into a temporary directory rather than read
// through, because a tarball has no index to seek — it is one pass, and readers
// would each have to start again.
func fetchGitHubTemplate(repoRef string) (fs.FS, error) {
	owner, repo, ref, sub := splitRepoRef(repoRef)
	if owner == "" || repo == "" {
		return nil, fmt.Errorf("cannot read a GitHub repository from %q", repoRef)
	}

	tarballURL := "https://codeload.github.com/" + owner + "/" + repo + "/tar.gz/" + ref
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(tarballURL)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", tarballURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: %s", tarballURL, resp.Status)
	}

	dir, err := os.MkdirTemp("", "gotail-template")
	if err != nil {
		return nil, err
	}
	limit := &io.LimitedReader{R: resp.Body, N: maxTemplateBytes}
	if err := extractTarGz(limit, dir); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("unpacking %s: %w", tarballURL, err)
	}
	if limit.N <= 0 {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("the template at %s is larger than %d bytes", tarballURL, maxTemplateBytes)
	}

	root, err := stripArchiveRoot(dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if sub != "" {
		root = filepath.Join(root, filepath.FromSlash(sub))
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			os.RemoveAll(dir)
			return nil, fmt.Errorf("the repository has no %q directory", sub)
		}
	}
	return &closingFS{FS: os.DirFS(root), closers: []io.Closer{removeAll{dir}}}, nil
}

// splitRepoRef reads "owner/repo" and the optional ref and subdirectory that a
// browser URL carries: owner/repo, owner/repo@ref, owner/repo/tree/ref/sub/dir.
func splitRepoRef(ref string) (owner, repo, revision, sub string) {
	parts := strings.Split(strings.Trim(ref, "/"), "/")
	if len(parts) < 2 {
		return "", "", "", ""
	}
	owner, repo = parts[0], parts[1]
	revision = "HEAD"

	rest := parts[2:]
	if at := strings.Index(repo, "@"); at >= 0 {
		repo, revision = repo[:at], repo[at+1:]
	}
	// /tree/<ref>/<sub...> is what a browser shows for a directory in a branch.
	if len(rest) >= 2 && (rest[0] == "tree" || rest[0] == "blob") {
		revision = rest[1]
		rest = rest[2:]
	}
	if len(rest) > 0 {
		sub = path.Join(rest...)
	}
	return owner, repo, revision, sub
}

// extractTarGz unpacks a .tar.gz into dir, refusing entries that would escape it.
func extractTarGz(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeJoin(dir, header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.Create(target)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			// Links, devices and anything else are not part of a template.
			continue
		}
	}
}

// safeJoin resolves name inside dir, refusing anything that climbs out. A
// downloaded archive is untrusted input, so this is checked rather than assumed.
//
// Absolute means either kind: on Windows a name starting with a separator is
// rooted at the current drive, which filepath.IsAbs does not report but
// filepath.Join would still honour.
func safeJoin(dir, name string) (string, error) {
	slashed := filepath.ToSlash(name)
	if strings.HasPrefix(slashed, "/") || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return "", fmt.Errorf("the template archive contains an absolute entry: %s", name)
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("the template archive contains an entry outside it: %s", name)
	}
	return filepath.Join(dir, clean), nil
}

// stripArchiveRoot drops the single top-level directory a GitHub tarball wraps
// its contents in (owner-repo-sha), so the template's own paths start at its root.
func stripArchiveRoot(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(dir, entries[0].Name()), nil
	}
	return dir, nil
}

// closingFS is a filesystem with something to release when the scaffold is
// written: an open archive, or a temporary directory that was unpacked into.
type closingFS struct {
	fs.FS
	closers []io.Closer
}

func (c *closingFS) Close() error {
	var errs []error
	for _, closer := range c.closers {
		if err := closer.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// removeAll is an io.Closer for a directory that should not outlive the command.
type removeAll struct{ dir string }

func (r removeAll) Close() error { return os.RemoveAll(r.dir) }

// closeTemplate releases whatever a template was read from, if anything.
func closeTemplate(files fs.FS) {
	if closer, ok := files.(io.Closer); ok {
		_ = closer.Close()
	}
}
