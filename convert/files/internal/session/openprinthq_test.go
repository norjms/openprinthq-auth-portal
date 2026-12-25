// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/configuration/schema"
)

func openPrintHQLimits() schema.SessionCookie {
	config := schema.SessionCookie{Domain: "example.com"}
	config.Inactivity, config.Expiration, config.RememberMe = 2*time.Hour, 12*time.Hour, 30*24*time.Hour

	return config
}

func TestOpenPrintHQSessionEnds(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }

	testCases := []struct {
		name               string
		username           string
		keep               bool
		signedIn, activity time.Duration
		ended              bool
	}{
		{"ShouldKeepFreshSession", "james", false, time.Minute, 0, false},
		{"ShouldKeepJustBeforeIdle", "james", false, 3 * time.Hour, 2*time.Hour - time.Second, false},
		{"ShouldEndAtIdle", "james", false, 3 * time.Hour, 2 * time.Hour, true},
		{"ShouldKeepBusyJustBeforeTotal", "james", false, 12*time.Hour - time.Second, 0, false},
		{"ShouldEndBusySessionAtTotal", "james", false, 12 * time.Hour, 0, true},
		{"ShouldNotEndRememberedWhenIdle", "james", true, 29 * 24 * time.Hour, 29 * 24 * time.Hour, false},
		{"ShouldEndRememberedAtTotal", "james", true, 30 * 24 * time.Hour, 0, true},
		{"ShouldNotEndWhenNobodySignedIn", "", false, 90 * 24 * time.Hour, 90 * 24 * time.Hour, false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := UserSession{Username: tc.username, KeepMeLoggedIn: tc.keep, FirstFactorAuthnTimestamp: ago(tc.signedIn), LastActivity: ago(tc.activity)}

			assert.Equal(t, tc.ended, s.Ended(openPrintHQLimits(), now))
		})
	}
}

func TestOpenPrintHQComputerSessionCountsFromItsOwnStart(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := UserSession{Username: "james", KeepMeLoggedIn: true, FirstFactorAuthnTimestamp: now.Add(-400 * 24 * time.Hour).Unix(),
		ComputerSince: now.Add(-29 * 24 * time.Hour).Unix()}
	assert.False(t, s.Ended(openPrintHQLimits(), now))

	s.ComputerSince = now.Add(-30 * 24 * time.Hour).Unix()
	assert.True(t, s.Ended(openPrintHQLimits(), now))
}

// Every part of Authelia reads the session here (the portal, OpenID Connect and forward auth), so one that is over
// must come back as nobody's from here, not only from forward auth.
func TestOpenPrintHQGetSessionForgetsEndedSession(t *testing.T) {
	config := schema.Session{}
	cookie := openPrintHQLimits()
	cookie.Name = "test_session"
	config.Cookies = []schema.SessionCookie{cookie}

	provider := NewProvider(config, nil)
	holder, err := provider.Get("example.com")
	require.NoError(t, err)

	ctx := &fasthttp.RequestCtx{}
	current, err := holder.GetSession(ctx)
	require.NoError(t, err)

	details := &authentication.UserDetails{Username: "james"}
	current.SetOneFactorPassword(time.Now(), details, false)
	require.NoError(t, holder.SaveSession(ctx, current))

	current, err = holder.GetSession(ctx)
	require.NoError(t, err)
	assert.Equal(t, "james", current.Username)

	current.LastActivity = time.Now().Add(-3 * time.Hour).Unix()
	require.NoError(t, holder.SaveSession(ctx, current))

	current, err = holder.GetSession(ctx)
	require.NoError(t, err)
	assert.Equal(t, "", current.Username)
}
