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

// openTemplate opens what --template names, or the built-in template without it. What is on the
// disk wins, so that "house/style" can be a directory as well as a GitHub repository. done
// closes it.
func openTemplate(where string) (files fs.FS, done func(), err error) {
	nothing := func() {}
	if where == "" {
		files, err = fs.Sub(scaffold, scaffoldRoot)
		return files, nothing, err
	}
	info, err := os.Stat(where)
	if repo, ok := githubRef(where); ok && err != nil {
		return fetchGitHubTemplate(repo)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading the template: %w", err)
	}
	if info.IsDir() {
		return os.DirFS(where), nothing, nil
	}
	archive, err := zip.OpenReader(where)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the template archive %q: %w", where, err)
	}
	return archive, func() { _ = archive.Close() }, nil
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

// fetchGitHubTemplate downloads a repository's tarball, which needs no git, and unpacks
// it into a temporary directory.
func fetchGitHubTemplate(repoRef string) (files fs.FS, done func(), err error) {
	owner, repo, ref, sub := splitRepoRef(repoRef)
	tarballURL := "https://codeload.github.com/" + owner + "/" + repo + "/tar.gz/" + ref
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(tarballURL)
	if err != nil {
		return nil, nil, fmt.Errorf("downloading %s: %w", tarballURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("downloading %s: %s", tarballURL, resp.Status)
	}

	dir, err := os.MkdirTemp("", "gotail-template")
	if err != nil {
		return nil, nil, err
	}
	done = func() { _ = os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			done()
		}
	}()
	if err := extractTarGz(resp.Body, dir, maxTemplateBytes); err != nil {
		return nil, nil, fmt.Errorf("unpacking %s: %w", tarballURL, err)
	}
	root, err := stripArchiveRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	root = filepath.Join(root, filepath.FromSlash(sub))
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, nil, fmt.Errorf("the repository has no %q directory", sub)
	}
	return os.DirFS(root), done, nil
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
