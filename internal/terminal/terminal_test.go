package terminal

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var start = Start{Name: "The Harbour Post", Version: "v0.1.3", Took: 180 * time.Millisecond, Site: "http://localhost:8080/", Admin: "http://localhost:8080/admin/", FirstAccount: "http://localhost:8080/admin/setup?token=ABC"}

func TestTheStartInAWindow(t *testing.T) {
	var b bytes.Buffer
	out := Out{w: &b, IsTerminal: true, isPlain: true}
	out.Start(start)
	want := `
   (\(\      The Harbour Post  GoTail v0.1.3, ready in 0.2 s
   ( ·.·)
   o(")(")   Site    http://localhost:8080/
             Admin   http://localhost:8080/admin/

  Create the first account:
  http://localhost:8080/admin/setup?token=ABC

  Press Ctrl+C to stop.

`
	if b.String() != want {
		t.Errorf("it says\n%s\nand not\n%s", &b, want)
	}

	b.Reset()
	out.Start(Start{Name: "Shop", Admin: "http://localhost/admin/"})
	want = `
   (\(\      Shop  GoTail, ready in 0.1 s
   ( ·.·)
   o(")(")   Admin   http://localhost/admin/

  Press Ctrl+C to stop.

`
	if b.String() != want {
		t.Errorf("without pages it says\n%s\nand not\n%s", &b, want)
	}
}

func TestTheStartInAFile(t *testing.T) {
	var b bytes.Buffer
	To(&b).Start(start)
	want := `The Harbour Post is running on GoTail v0.1.3.
Site: http://localhost:8080/
Admin: http://localhost:8080/admin/
Create the first account: http://localhost:8080/admin/setup?token=ABC
`
	if b.String() != want {
		t.Errorf("it says\n%s\nand not\n%s", &b, want)
	}
}

func TestARequestWithWhatTheLogSaysAboutIt(t *testing.T) {
	var b bytes.Buffer
	out := Out{w: &b, IsTerminal: true}
	log := slog.New(out.Log())
	handler := out.Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			log.ErrorContext(r.Context(), "gotail: site: server error", "method", r.Method, "path", r.URL.Path, "error", errors.New("no field “Sumary”"))
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	for _, url := range []string{"/broken?token=secret", "/a%0Ab"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", url, nil))
	}
	log.Warn("gotail: by the way", "field", "x")
	got := regexp.MustCompile(`\d\d:\d\d:\d\d`).ReplaceAllString(b.String(), "15:04:05")
	got = regexp.MustCompile(`[ \d]{3,} ms`).ReplaceAllString(got, "  1 ms") // on a slow computer it takes longer
	want := "  \x1b[90m15:04:05\x1b[0m  \x1b[91m500\x1b[0m  GET   /broken                       \x1b[90m  1 ms\x1b[0m\n" +
		"                 \x1b[91mno field “Sumary”\x1b[0m\n" +
		"  \x1b[90m15:04:05\x1b[0m  \x1b[32m200\x1b[0m  GET   /a%0Ab                        \x1b[90m  1 ms\x1b[0m\n" +
		"  \x1b[90m15:04:05\x1b[0m  \x1b[33mwarning\x1b[0m  by the way\x1b[90m field=x\x1b[0m\n"
	if got != want {
		t.Errorf("it prints\n%q\nand not\n%q", got, want)
	}
}

// The requests are printed with Config.Debug.
func TestRequestsHideNothingFromAHandler(t *testing.T) {
	read := make(chan struct{})
	server := httptest.NewServer(To(io.Discard).Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/socket" {
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 6\r\n\r\nsocket")
			return
		}
		_, _ = io.WriteString(w, "stream")
		w.(http.Flusher).Flush()
		<-read
	})))
	defer server.Close()
	for _, want := range []string{"stream", "socket"} {
		res, err := http.Get(server.URL + "/" + want)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 6)
		if _, err := io.ReadFull(res.Body, got); err != nil || string(got) != want {
			t.Errorf("/%s sends %q, %v", want, got, err)
		}
		if want == "stream" {
			close(read) // not before the first words have arrived
		}
		res.Body.Close()
	}
}

// Go puts a large file of a form into the folder for temporary files, and only deletes it for the request that its server has made.
func TestAFileInAFormLeavesNothingBehind(t *testing.T) {
	var stored string
	server := httptest.NewServer(To(io.Discard).Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1); err != nil {
			t.Error(err)
			return
		}
		file, err := r.MultipartForm.File["photo"][0].Open()
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		if onDisk, ok := file.(*os.File); ok {
			stored = onDisk.Name()
		}
	})))
	defer server.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	photo, err := form.CreateFormFile("photo", "quay.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := photo.Write(make([]byte, 20<<20)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(server.URL, form.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if stored == "" {
		t.Fatal("the file was not on the disk")
	}
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Errorf("%s is still there: %v", stored, err)
	}
}

func TestSay(t *testing.T) {
	var b bytes.Buffer
	To(&b).Say("Stopped.")
	Out{w: &b, IsTerminal: true}.Say("Stopped.")
	if got := b.String(); got != "Stopped.\n  \x1b[90mStopped.\x1b[0m\n" || strings.Count(got, "\n") != 2 {
		t.Errorf("%q", got)
	}
}
