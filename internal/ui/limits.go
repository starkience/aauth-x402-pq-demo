// Live-run limits: passcode attempts and the daily cap.

package ui

import (
	"crypto/subtle"
	"time"
)

// wrongPasscodeLimit wrong passcodes per minute, server-wide, lock live
// mode for a minute: at most ~14,400 guesses a day.
const wrongPasscodeLimit = 10

type passResult int

const (
	passOK passResult = iota
	passWrong
	passLocked
)

// checkPasscode checks the live passcode and counts wrong ones server-wide.
// During a lockout every attempt is refused, whatever the passcode.
func (s *Server) checkPasscode(code string) passResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Before(s.lockUntil) {
		return passLocked
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.o.LivePasscode)) == 1 {
		return passOK
	}
	if now.Sub(s.wrongSince) > time.Minute {
		s.wrongSince, s.wrongCount = now, 0
	}
	s.wrongCount++
	if s.wrongCount >= wrongPasscodeLimit {
		s.lockUntil, s.wrongCount = now.Add(time.Minute), 0
		s.o.Log.Warn("live mode locked: too many wrong passcodes")
	}
	return passWrong
}

// refundLive gives back one of today's live runs.
func (s *Server) refundLive() {
	s.mu.Lock()
	if s.liveDay == utcDay() && s.liveCount > 0 {
		s.liveCount--
	}
	s.mu.Unlock()
}

func utcDay() string { return time.Now().UTC().Format("2006-01-02") }
