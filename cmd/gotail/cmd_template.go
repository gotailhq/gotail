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

// maxTemplateBytes limits the unpacked size of a GitHub template.
const maxTemplateBytes = 64 << 20

// templateSource is where a project's template comes from.
type templateSource int

const (
	templateEmbedded templateSource = iota
	templateDir
	templateZip
	templateGitHub
)

// resolveTemplate returns the built-in template.
func resolveTemplate() (fs.FS, error) { return fs.Sub(scaffold, scaffoldRoot) }

// resolveTemplateArg opens the template that --template names.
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

// classifyTemplate tells what kind of template value names. What is on the disk wins, so
// that "house/style" can be a directory as well as a GitHub repository.
func classifyTemplate(value string) (templateSource, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return templateEmbedded, ""
	}
	if info, err := os.Stat(trimmed); err == nil {
		if info.IsDir() {
			return templateDir, trimmed
		}
		return templateZip, trimmed
	}
	if ref, ok := githubRef(trimmed); ok {
		return templateGitHub, ref
	}
	// A local path that is not there yet, but names a zip.
	if strings.HasSuffix(strings.ToLower(trimmed), ".zip") {
		return templateZip, trimmed
	}
	return templateDir, trimmed
}

// githubRef reports whether value names a GitHub repository, and returns its owner/repo
// part with any ref and subdirectory. It accepts:
//
//	owner/repo
//	owner/repo@ref
//	github.com/owner/repo
//	https://github.com/owner/repo/tree/<ref>/<subdir>
//	git@github.com:owner/repo.git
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
		// Bare owner/repo or owner/repo@ref.
		parts := strings.Split(trimmed, "/")
		if strings.Trim(parts[0], ".") == "" || strings.ContainsAny(trimmed, `:\`) {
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

func openTemplateZip(file string) (fs.FS, error) {
	reader, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("reading the template archive %q: %w", file, err)
	}
	// The archive must stay open while the template is read.
	return &closingFS{FS: reader, closers: []io.Closer{reader}}, nil
}

// fetchGitHubTemplate downloads a repository's tarball, which needs no git, and unpacks
// it into a temporary directory.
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
	if err := extractTarGz(resp.Body, dir, maxTemplateBytes); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("unpacking %s: %w", tarballURL, err)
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

// splitRepoRef reads owner/repo, owner/repo@ref and owner/repo/tree/ref/sub/dir.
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
	if len(rest) >= 2 && (rest[0] == "tree" || rest[0] == "blob") {
		revision = rest[1]
		rest = rest[2:]
	}
	if len(rest) > 0 {
		sub = path.Join(rest...)
	}
	return owner, repo, revision, sub
}

// extractTarGz unpacks a .tar.gz of at most maxBytes into dir, refusing entries that would
// escape it.
func extractTarGz(r io.Reader, dir string, maxBytes int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()

	limit := &io.LimitedReader{R: gz, N: maxBytes}
	tr := tar.NewReader(limit)
	for {
		header, err := tr.Next()
		if limit.N <= 0 {
			return fmt.Errorf("it is larger than %d MiB", maxBytes>>20)
		}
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

// safeJoin resolves name inside dir and refuses anything that climbs out, because the
// archive is untrusted. On Windows a name that starts with a separator is rooted at the
// current drive, which filepath.IsAbs does not report.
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

// stripArchiveRoot returns the one directory that a GitHub tarball wraps its contents in.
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

// closingFS is a filesystem to release once the scaffold is written.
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

// removeAll is an io.Closer that deletes a temporary directory.
type removeAll struct{ dir string }

func (r removeAll) Close() error { return os.RemoveAll(r.dir) }

func closeTemplate(files fs.FS) {
	if closer, ok := files.(io.Closer); ok {
		_ = closer.Close()
	}
}
