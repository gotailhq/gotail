// Package httpstatus remembers the status that a handler answers with.
package httpstatus

import (
	"bufio"
	"cmp"
	"net"
	"net/http"
)

// Recorder is a ResponseWriter that keeps the first status, which is the one that is sent.
type Recorder struct {
	http.ResponseWriter
	status int
}

// Status is 200 for a handler that has not written any.
func (w *Recorder) Status() int { return cmp.Or(w.status, http.StatusOK) }

// HasAnswered is true when nothing else can be answered any more.
func (w *Recorder) HasAnswered() bool { return w.status != 0 }

func (w *Recorder) WriteHeader(code int) {
	w.status = cmp.Or(w.status, code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *Recorder) Write(b []byte) (int, error) {
	w.status = w.Status()
	return w.ResponseWriter.Write(b)
}

// A live stream asks for http.Flusher and a WebSocket for http.Hijacker, without a look at Unwrap.

func (w *Recorder) Flush() { _ = w.FlushError() }

func (w *Recorder) FlushError() error {
	w.status = w.Status()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *Recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// Forget takes out what a handler has said about an answer that it has not given, or a browser would keep the page for errors for a day,
// or offer it as a download.
func (w *Recorder) Forget() {
	for _, name := range []string{"Cache-Control", "Content-Disposition", "Content-Encoding", "Content-Length", "Etag", "Expires", "Last-Modified"} {
		w.Header().Del(name)
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *Recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
