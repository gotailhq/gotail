package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// pipes takes connections in memory. With synctest an hour is over as soon as everybody waits.
type pipes struct {
	net.Listener
	dialled chan net.Conn
	closed  chan struct{}
}

type pipe struct{ net.Conn }

func (pipe) CloseWrite() error { return nil }

func (p pipes) Close() error { close(p.closed); return nil }

func (p pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.dialled:
		return c, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

func (p pipes) dial(context.Context, string, string) (net.Conn, error) {
	ours, theirs := net.Pipe()
	p.dialled <- pipe{theirs}
	return ours, nil
}

// served runs test against a server that answers with handle.
func served(t *testing.T, handle http.HandlerFunc, test func(t *testing.T, server pipes)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		server := pipes{dialled: make(chan net.Conn), closed: make(chan struct{})}
		ctx, stop := context.WithCancel(t.Context())
		stopped := make(chan error, 1)
		go func() { stopped <- Until(ctx, server, handle, nil, func(string) {}) }()
		test(t, server)
		stop()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
}

func TestWhatMovesIsNotCut(t *testing.T) {
	file := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MB
	handle := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/upload":
			n, err := io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, n>>20, " MB ", err)
		case "/file":
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(file))
		case "/page":
			_, _ = w.Write(file)
		case "/stream":
			for range 20 {
				fmt.Fprint(w, "news ")
				_ = http.NewResponseController(w).Flush()
				time.Sleep(10 * time.Minute)
			}
		case "/work", "/ignored": // the second one does not look at what was sent
			if r.URL.Path == "/work" {
				_, _ = io.Copy(io.Discard, r.Body)
			}
			time.Sleep(2 * time.Hour)
			fmt.Fprint(w, "begins ")
			_ = http.NewResponseController(w).Flush()
			time.Sleep(time.Hour)
			fmt.Fprint(w, r.Context().Err())
		case "/log": // has got another line meanwhile
			w.Header().Set("Content-Length", "100000")
			_, _ = io.Copy(w, io.LimitReader(bytes.NewReader(file), 100_100))
		}
	}
	for path, want := range map[string]string{
		"/upload": "12 MB <nil>", "/file": string(file), "/page": string(file), "/log": string(file[:100_000]),
		"/stream": strings.Repeat("news ", 20), "/work": "begins <nil>", "/ignored": "begins <nil>",
	} {
		t.Run(path[1:], func(t *testing.T) {
			served(t, handle, func(t *testing.T, server pipes) {
				tr := &http.Transport{DialContext: server.dial}
				defer tr.CloseIdleConnections()
				sent := io.Reader(bytes.NewReader(file[:100_000]))
				if path == "/upload" {
					read, write := io.Pipe()
					go func() {
						for range 12 {
							_, _ = write.Write(make([]byte, 1<<20))
							time.Sleep(10 * time.Minute)
						}
						write.Close()
					}()
					sent = read
				}
				res, err := (&http.Client{Transport: tr}).Post("http://server"+path, "text/plain", sent)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				var got strings.Builder
				for err == nil {
					_, err = io.CopyN(&got, res.Body, 1<<20)
					time.Sleep(10 * time.Minute)
				}
				if err != io.EOF || got.String() != want {
					t.Errorf("%d bytes arrived: %.40q, %v", got.Len(), got.String(), err)
				}
			})
		})
	}
}

func TestWhatStandsStillIsCut(t *testing.T) {
	for what, request := range map[string]string{
		"an upload that stops":                "POST /upload HTTP/1.1\r\nHost: a\r\nContent-Length: 1000\r\n\r\nabc",
		"an upload that hardly moves":         "POST /upload HTTP/1.1\r\nHost: a\r\nContent-Length: 1000\r\n\r\n",
		"an upload that nobody has asked for": "POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 1000\r\n\r\nabc",
		"an answer that nobody reads":         "GET /answer HTTP/1.1\r\nHost: a\r\n\r\n",
	} {
		t.Run(what, func(t *testing.T) {
			var ended error
			handle := func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/upload":
					_, ended = io.Copy(io.Discard, r.Body)
				case "/answer":
					_, ended = w.Write(make([]byte, 1<<20))
				}
			}
			served(t, handle, func(t *testing.T, server pipes) {
				c, _ := server.dial(t.Context(), "", "")
				defer c.Close()
				began := time.Now()
				if _, err := io.WriteString(c, request); err != nil {
					t.Fatal(err)
				}
				switch what {
				case "an upload that hardly moves":
					go func() { _, _ = io.Copy(io.Discard, c) }()
					for err := error(nil); err == nil; time.Sleep(time.Minute) {
						_, err = io.WriteString(c, "x")
					}
				case "an answer that nobody reads":
					time.Sleep(patience + time.Minute)
				default:
					_, _ = io.Copy(io.Discard, c) // until the server hangs up
				}
				if took := time.Since(began); took < patience || took > patience+3*time.Minute {
					t.Errorf("it ended after %s", took)
				}
			})
			if isCut := errors.Is(ended, os.ErrDeadlineExceeded); isCut != (what != "an upload that nobody has asked for") {
				t.Errorf("the handler ended with %v", ended)
			}
		})
	}
}

// http.ResponseController and http.Hijacker do what they always do.
func TestAHandlerSeesToItsOwnDeadlines(t *testing.T) {
	const answer = 1 << 20
	var took time.Duration
	var ended error
	handle := func(w http.ResponseWriter, r *http.Request) {
		began, own := time.Now(), http.NewResponseController(w)
		switch r.URL.Path {
		case "/longer":
			_ = own.SetReadDeadline(began.Add(time.Hour))
			_, ended = io.Copy(io.Discard, r.Body)
		case "/none":
			_ = own.SetReadDeadline(time.Time{})
			_, ended = io.Copy(io.Discard, r.Body)
		case "/shorter":
			_ = own.SetWriteDeadline(began.Add(time.Minute))
			_, ended = w.Write(make([]byte, answer))
		case "/hijacked":
			c, both, err := own.Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_, _ = both.ReadString('\n')
			_, ended = c.Write(make([]byte, answer))
		}
		took = time.Since(began)
	}
	for path, c := range map[string]struct {
		text, later string // sent after two hours
		reads       int    // after two more
		took        time.Duration
		isCut       bool
	}{
		"/longer":   {text: "Content-Length: 10\r\n\r\nhel", took: time.Hour, isCut: true},
		"/none":     {text: "Content-Length: 10\r\n\r\nhel", later: "lo again", took: 2 * time.Hour},
		"/shorter":  {text: "\r\n", took: time.Minute, isCut: true},
		"/hijacked": {text: "\r\n", later: "hello\n", reads: answer, took: 4 * time.Hour},
	} {
		t.Run(path[1:], func(t *testing.T) {
			served(t, handle, func(t *testing.T, server pipes) {
				client, _ := server.dial(t.Context(), "", "")
				defer client.Close()
				_, _ = io.WriteString(client, "POST "+path+" HTTP/1.1\r\nHost: a\r\n"+c.text)
				time.Sleep(2 * time.Hour)
				if c.later != "" {
					_, _ = io.WriteString(client, c.later)
				}
				time.Sleep(2 * time.Hour)
				if n, _ := io.CopyN(io.Discard, client, int64(c.reads)); n != int64(c.reads) {
					t.Errorf("%d of %d bytes arrived", n, c.reads)
				}
				synctest.Wait()
				if isCut := errors.Is(ended, os.ErrDeadlineExceeded); took != c.took || isCut != c.isCut || !isCut && ended != nil {
					t.Errorf("it ended after %s with %v, want %s", took, ended, c.took)
				}
			})
		})
	}
}

// Whatever a handler does with the body of one request, the next one on the connection knows nothing of it.
func TestARequestLeavesNothingToTheNext(t *testing.T) {
	name := ""
	served(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if err := r.ParseMultipartForm(1); err != nil { // the rest of the form goes to a file
				t.Error(err)
				return
			}
			file, _, err := r.FormFile("picture")
			if err != nil {
				t.Error(err)
				return
			}
			name = file.(*os.File).Name()
			file.Close()
			r.Body.Close()
			_, _ = r.Body.Read(make([]byte, 1))
			time.Sleep(2 * patience)
		}
		fmt.Fprint(w, r.Context().Err())
	}, func(t *testing.T, server pipes) {
		tr := &http.Transport{DialContext: server.dial}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr}
		var form bytes.Buffer
		parts := multipart.NewWriter(&form)
		part, _ := parts.CreateFormFile("picture", "boat.jpg")
		_, _ = io.WriteString(part, "a boat")
		parts.Close()
		for _, ask := range []func() (*http.Response, error){
			func() (*http.Response, error) {
				return client.Post("http://server/", parts.FormDataContentType(), &form)
			},
			func() (*http.Response, error) { return client.Get("http://server/") },
		} {
			res, err := ask()
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(got) != "<nil>" {
				t.Errorf("%s: the request was stopped: %s", res.Request.Method, got)
			}
		}
	})
	if _, err := os.Stat(name); name == "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the form leaves the file %q: %v", name, err)
	}
}
