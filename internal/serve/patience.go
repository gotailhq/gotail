package serve

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// patience is how long a browser may stand still while it sends a request or takes an answer.
// Every kilobyte that moves makes up for a second of waiting. ReadTimeout and WriteTimeout of
// http.Server would count the whole time instead, and also cut a large upload, a slow download
// or a live stream that does well.
const patience = 15 * time.Minute

// side is one direction of a connection.
type side struct {
	set    func(time.Time) error // the deadline of the connection
	mu     sync.Mutex
	isOwn  bool          // somebody else sees to the deadline
	waited time.Duration // this much of the patience is gone
}

// begin gives a request the whole patience.
func (s *side) begin() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.isOwn, s.waited = false, 0
}

// own is for http.Server, a handler, or whoever has hijacked the connection. What they say counts
// until the next request, also that there is no deadline. The server says so when all of a request
// is here: from then on it only listens for the end of the connection.
func (s *side) own(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.isOwn = true
	return s.set(t)
}

// move runs a Read or a Write, and says how many bytes it has moved.
func (s *side) move(step func() (int, error)) (int, error) {
	began := time.Now()
	s.mu.Lock()
	if !s.isOwn {
		_ = s.set(began.Add(patience - s.waited))
	}
	s.mu.Unlock()
	n, err := step()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waited = max(0, s.waited+time.Since(began)-time.Duration(n)*time.Millisecond)
	return n, err
}

// conn is a connection that is cut when it stands still for too long.
type conn struct {
	tcpConn
	writing sync.Mutex
	in, out side
}

// tcpConn is what http.Server needs of a *net.TCPConn.
type tcpConn interface {
	net.Conn
	CloseWrite() error
}

func (c *conn) SetReadDeadline(t time.Time) error  { return c.in.own(t) }
func (c *conn) SetWriteDeadline(t time.Time) error { return c.out.own(t) }
func (c *conn) SetDeadline(t time.Time) error      { return errors.Join(c.in.own(t), c.out.own(t)) }

func (c *conn) Read(p []byte) (int, error) {
	return c.in.move(func() (int, error) { return c.tcpConn.Read(p) })
}

// ReadFrom sends a file as Write does. That of a *net.TCPConn would send the whole file in one go.
func (c *conn) ReadFrom(r io.Reader) (int64, error) { return io.Copy(struct{ io.Writer }{c}, r) }

// Write sends p in parts, so that a long one counts as moving.
func (c *conn) Write(p []byte) (written int, err error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	for {
		part := p[written:min(written+64<<10, len(p))]
		n, err := c.out.move(func() (int, error) { return c.tcpConn.Write(part) })
		written += n
		if err != nil || written == len(p) {
			return written, err
		}
	}
}

type listener struct{ net.Listener }

func (l listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	tcp, ok := c.(tcpConn)
	if err != nil || !ok {
		return c, err
	}
	return &conn{tcpConn: tcp, in: side{set: tcp.SetReadDeadline}, out: side{set: tcp.SetWriteDeadline}}, nil
}

type connKey struct{}

func withConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// patient has patience with every request.
func patient(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := r.Context().Value(connKey{}).(*conn); ok {
			c.out.begin()
			if r.Body != http.NoBody {
				c.in.begin()
			}
		}
		next.ServeHTTP(w, r)
	})
}
