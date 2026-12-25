package spa

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"gotail.org/frontend"
)

// asset is a file of the admin, as browsers get it.
type asset struct {
	mime    string
	sum     string // hash of body
	body    []byte
	gzipped []byte // nil when that saves little
}

func newAsset(body []byte, mime string) asset {
	sum := sha256.Sum256(body)
	a := asset{mime: mime, sum: hex.EncodeToString(sum[:8]), body: body}
	var small bytes.Buffer
	gz := gzip.NewWriter(&small)
	_, _ = gz.Write(body)
	_ = gz.Close()
	if small.Len() < len(body)*9/10 {
		a.gzipped = small.Bytes()
	}
	return a
}

var files sync.Map // path in frontend/dist -> asset

// built returns a file of frontend/dist.
func built(name string) (asset, bool) {
	if known, ok := files.Load(name); ok {
		return known.(asset), true
	}
	body, err := frontend.Dist.ReadFile("dist/" + name)
	if err != nil {
		return asset{}, false
	}
	mime, ok := mimes[strings.ToLower(path.Ext(name))]
	if !ok {
		mime = http.DetectContentType(body)
	}
	a := newAsset(body, mime)
	files.Store(name, a)
	return a, true
}

// mimes are fixed here, because package mime asks the registry on Windows, and that can be wrong.
var mimes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".html": "text/html; charset=utf-8", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".ico": "image/x-icon", ".woff2": "font/woff2",
}

// send answers with the file. versioned says that the URL names these very bytes.
func (a asset) send(w http.ResponseWriter, r *http.Request, versioned bool) {
	h := w.Header()
	etag := `W/"` + a.sum + `"` // weak, because it stands for both encodings
	h.Set("ETag", etag)
	h.Set("Vary", "Accept-Encoding")
	if versioned {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := a.body
	if a.gzipped != nil && acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		body = a.gzipped
	}
	h.Set("Content-Type", a.mime)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func acceptsGzip(r *http.Request) bool {
	for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, weight, _ := strings.Cut(strings.ReplaceAll(coding, " ", ""), ";")
		if strings.EqualFold(name, "gzip") {
			q, err := strconv.ParseFloat(strings.TrimPrefix(weight, "q="), 64)
			return err != nil || q > 0
		}
	}
	return false
}

// etagMatches reports whether an If-None-Match header covers the ETag.
func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && (candidate == etag || candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(etag, "W/")) {
			return true
		}
	}
	return false
}
