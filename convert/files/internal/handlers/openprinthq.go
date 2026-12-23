// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"strconv"
	"time"

	"github.com/authelia/authelia/v4/internal/configuration/schema"
	"github.com/authelia/authelia/v4/internal/session"
)

var (
	headerActivity     = []byte("X-OpenPrintHQ-Activity")
	headerSecFetchMode = []byte("Sec-Fetch-Mode")
	headerSecFetchDest = []byte("Sec-Fetch-Dest")

	headerRemoteSessionSince = []byte("Remote-Session-Since")
	headerRemoteSessionIdle  = []byte("Remote-Session-Idle")
	headerRemoteSessionEnds  = []byte("Remote-Session-Ends")
)

// isUserActivity is whether a request forward auth is asked about is a person doing something: opening a page, or
// OpenPrintHQ's pages saying that someone moved, typed or clicked. Pages also ask for things by themselves, all day
// (a printer's state, a camera picture), and those must not keep a session alive that nobody uses.
func isUserActivity(ctx AuthzContext) bool {
	if string(ctx.GetRequestHeaderValue(headerActivity)) == "1" {
		return true
	}

	return string(ctx.GetRequestHeaderValue(headerSecFetchMode)) == "navigate" &&
		string(ctx.GetRequestHeaderValue(headerSecFetchDest)) == "document"
}

// SessionTimes are what an app is told about the session, in Unix time: when the person last typed their password,
// when it ends if they do nothing more (0 for never), and when it ends whatever they do.
type SessionTimes struct {
	Since, Idle, Ends int64
}

func newSessionTimes(s *session.UserSession, config schema.SessionCookie) *SessionTimes {
	if s.Username == "" {
		return nil
	}

	unix := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}

		return t.Unix()
	}

	idle, end := s.Limits(config)

	return &SessionTimes{Since: s.FirstFactorAuthnTimestamp, Idle: unix(idle), Ends: unix(end)}
}

func setSessionTimes(ctx AuthzContext, times *SessionTimes) {
	if times == nil {
		return
	}

	ctx.SetResponseHeaderValue(headerRemoteSessionSince, strconv.FormatInt(times.Since, 10))
	ctx.SetResponseHeaderValue(headerRemoteSessionIdle, strconv.FormatInt(times.Idle, 10))
	ctx.SetResponseHeaderValue(headerRemoteSessionEnds, strconv.FormatInt(times.Ends, 10))
}
