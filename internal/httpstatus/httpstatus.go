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

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *Recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
