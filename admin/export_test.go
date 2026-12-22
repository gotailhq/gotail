package admin

import "time"

// StopLoginClock makes the waits between failed sign-ins last for the rest of the test.
func (s *Server) StopLoginClock() {
	now := time.Now()
	s.loginLimiter().SetClock(func() time.Time { return now })
}

func (s *Server) MaxUploadSize() int64 { return s.maxUploadSize }
