package admin_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// file_url is /media/ plus the path the file is stored at.
func TestUploadedMediaURLIsTheStoredPath(t *testing.T) {
	env := newEnv(t)

	rec := uploadStatus(t, env, "/admin/api/media/upload", "Holiday Snap.PNG", makePNG(t, 8, 8))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Image struct {
			FileURL string `json:"file_url"`
		} `json:"image"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	url := out.Image.FileURL
	if url != "/media/images/original/holiday-snap.png" {
		t.Errorf("file_url = %q, want the slug of the uploaded filename and the sniffed extension", url)
	}

	path := strings.TrimPrefix(url, "/media/")
	rc, err := env.media.Storage().Get(t.Context(), path)
	if err != nil {
		t.Fatalf("the URL from the API does not name a stored file: %v", err)
	}
	_ = rc.Close()
}

func TestDocumentDownloadNameFollowsTheRecord(t *testing.T) {
	env := newEnv(t)

	rec := uploadStatus(t, env, "/admin/api/documents/upload", "draft-v2-final.txt", []byte("hello"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Document struct {
			ID      uint   `json:"id"`
			FileURL string `json:"file_url"`
		} `json:"document"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Document.FileURL != "/media/documents/draft-v2-final.txt" {
		t.Errorf("file_url = %q, want the slug of the uploaded filename", out.Document.FileURL)
	}

	path := strings.TrimPrefix(out.Document.FileURL, "/media/")
	if name := env.media.DownloadNameForFile(t.Context(), path); name == "" {
		t.Error("a download would be named by the hash: DownloadNameForFile returned nothing")
	} else if !strings.Contains(name, "draft-v2-final") {
		t.Errorf("download name = %q, want the uploaded name until the record is renamed", name)
	}
}
