// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"time"

	"github.com/authelia/authelia/v4/internal/configuration/schema"
)

// Limits returns when this session ends: idle is when it ends if nobody does anything more (the zero time when it
// has no idle limit, as with "Keep me signed in"), and end is when it ends whatever happens.
func (s *UserSession) Limits(config schema.SessionCookie) (idle, end time.Time) {
	if !s.KeepMeLoggedIn && config.Inactivity > 0 {
		idle = time.Unix(s.LastActivity, 0).Add(config.Inactivity)
	}

	limit := config.Expiration
	if s.KeepMeLoggedIn {
		limit = config.RememberMe
	}

	// A connected computer's session is made anew from its grant, long after the password was typed.
	since := s.FirstFactorAuthnTimestamp
	if s.ComputerSince != 0 {
		since = s.ComputerSince
	}

	if limit > 0 {
		end = time.Unix(since, 0).Add(limit)
	}

	return idle, end
}

// Ended is whether a signed in session is over at this moment.
func (s *UserSession) Ended(config schema.SessionCookie, now time.Time) bool {
	if s.Username == "" {
		return false
	}

	idle, end := s.Limits(config)

	return (!idle.IsZero() && !now.Before(idle)) || (!end.IsZero() && !now.Before(end))
}
