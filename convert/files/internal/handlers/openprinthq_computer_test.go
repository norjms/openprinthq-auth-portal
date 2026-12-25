// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/mocks"
	"github.com/authelia/authelia/v4/internal/session"
)

func openPrintHQComputer(t *testing.T) *mocks.MockAutheliaCtx {
	mock := mocks.NewMockAutheliaCtx(t)
	mock.Ctx.Configuration.Session.Secret = "a secret of this installation"
	mock.Ctx.Request.Header.Del("X-Forwarded-For")

	return mock
}

func openPrintHQSignIn(t *testing.T, mock *mocks.MockAutheliaCtx, change func(s *session.UserSession)) {
	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)

	s.SetOneFactorPassword(mock.Ctx.GetClock().Now().Add(-time.Minute), &authentication.UserDetails{Username: "james"}, false)
	change(&s)
	require.NoError(t, mock.Ctx.SaveSession(s))
}

func openPrintHQGrant(t *testing.T, mock *mocks.MockAutheliaCtx) string {
	ComputerGrantPOST(mock.Ctx)
	require.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())

	answer := struct {
		Data bodyComputerGrant `json:"data"`
	}{}
	require.NoError(t, json.Unmarshal(mock.Ctx.Response.Body(), &answer))

	return answer.Data.Grant
}

func openPrintHQTrade(t *testing.T, mock *mocks.MockAutheliaCtx, grant string) {
	body, err := json.Marshal(bodyComputerGrant{Grant: grant})
	require.NoError(t, err)

	mock.Ctx.Response.Reset()
	mock.Ctx.Request.SetBody(body)
	ComputerSessionPOST(mock.Ctx)
}

func TestOpenPrintHQComputerSignsInFromItsGrant(t *testing.T) {
	mock := openPrintHQComputer(t)
	defer mock.Close()

	openPrintHQSignIn(t, mock, func(s *session.UserSession) {})
	grant := openPrintHQGrant(t, mock)
	require.NoError(t, mock.Ctx.DestroySession())

	mock.UserProviderMock.EXPECT().GetDetails("james").Return(&authentication.UserDetails{Username: "james", Groups: []string{"users"}}, nil)
	openPrintHQTrade(t, mock, grant)
	assert.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())

	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)

	now := mock.Ctx.GetClock().Now()
	assert.Equal(t, "james", s.Username)
	assert.Equal(t, []string{"users"}, s.Groups)
	assert.True(t, s.KeepMeLoggedIn)
	assert.Equal(t, now.Unix(), s.ComputerSince)
	assert.Equal(t, now.Add(-time.Minute).Unix(), s.FirstFactorAuthnTimestamp)
	assert.Equal(t, authentication.OneFactor, s.AuthenticationLevel(false))
}

func TestOpenPrintHQComputerGrantIsRefused(t *testing.T) {
	testCases := []struct {
		name     string
		prepare  func(t *testing.T, mock *mocks.MockAutheliaCtx)
		expected int
	}{
		{"ShouldRefuseNobody", func(t *testing.T, mock *mocks.MockAutheliaCtx) {}, fasthttp.StatusUnauthorized},
		{"ShouldRefuseFromOutside", func(t *testing.T, mock *mocks.MockAutheliaCtx) {
			openPrintHQSignIn(t, mock, func(s *session.UserSession) {})
			mock.Ctx.Request.Header.Set("X-Forwarded-For", "192.0.2.1")
		}, fasthttp.StatusForbidden},
		{"ShouldRefuseAnOldPassword", func(t *testing.T, mock *mocks.MockAutheliaCtx) {
			openPrintHQSignIn(t, mock, func(s *session.UserSession) {
				s.FirstFactorAuthnTimestamp = mock.Ctx.GetClock().Now().Add(-11 * time.Minute).Unix()
			})
		}, fasthttp.StatusForbidden},
		{"ShouldRefuseAnotherComputer", func(t *testing.T, mock *mocks.MockAutheliaCtx) {
			openPrintHQSignIn(t, mock, func(s *session.UserSession) { s.ComputerSince = mock.Ctx.GetClock().Now().Unix() })
		}, fasthttp.StatusForbidden},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mock := openPrintHQComputer(t)
			defer mock.Close()

			tc.prepare(t, mock)
			ComputerGrantPOST(mock.Ctx)
			assert.Equal(t, tc.expected, mock.Ctx.Response.StatusCode())
			assert.NotContains(t, string(mock.Ctx.Response.Body()), "grant")
		})
	}
}

func TestOpenPrintHQComputerSessionIsRefused(t *testing.T) {
	sealed := func(username, secret string) string {
		grant, err := computerGrant{Username: username, First: 1}.seal(secret)
		require.NoError(t, err)

		return grant
	}

	const secret = "a secret of this installation"

	good := sealed("james", secret)

	testCases := []struct {
		name, grant string
		outside     bool
		gone        bool
	}{
		{"ShouldRefuseNothing", "", false, false},
		{"ShouldRefuseAnotherSecret", sealed("james", "another"), false, false},
		{"ShouldRefuseAChangedName", sealed("admin", "another")[:20] + good[20:], false, false},
		{"ShouldRefuseNoName", sealed("", secret), false, false},
		{"ShouldRefuseFromOutside", good, true, false},
		{"ShouldRefuseSomebodyRemoved", good, false, true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mock := openPrintHQComputer(t)
			defer mock.Close()

			if tc.outside {
				mock.Ctx.Request.Header.Set("X-Forwarded-For", "192.0.2.1")
			}

			if tc.gone {
				mock.UserProviderMock.EXPECT().GetDetails("james").Return(nil, errors.New("no such user"))
			}

			openPrintHQTrade(t, mock, tc.grant)
			assert.Equal(t, fasthttp.StatusForbidden, mock.Ctx.Response.StatusCode())

			s, err := mock.Ctx.GetSession()
			require.NoError(t, err)
			assert.Equal(t, "", s.Username)
		})
	}
}
