package admin

import "time"

// StopLoginClock makes the waits between failed sign-ins last for the rest of the test.
func (s *Server) StopLoginClock() {
	now := time.Now()
	s.loginLimits.SetClock(func() time.Time { return now })
}
