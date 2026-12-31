// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/configuration/schema"
	"github.com/authelia/authelia/v4/internal/mocks"
)

const openPrintHQSecret = "the hub's own secret"

func openPrintHQHub(t *testing.T, mock *mocks.MockAutheliaCtx, body any) {
	digest, err := schema.DecodePasswordDigest("$plaintext$" + openPrintHQSecret)
	require.NoError(t, err)

	mock.Ctx.Configuration.IdentityProviders.OIDC = &schema.IdentityProvidersOpenIDConnect{
		Clients: []schema.IdentityProvidersOpenIDConnectClient{{ID: hubClient + "-models", Secret: digest}, {ID: hubClient, Secret: digest}, {ID: "shop"}},
	}

	data, err := json.Marshal(body)
	require.NoError(t, err)

	mock.Ctx.Request.Header.Del("X-Forwarded-For")
	mock.Ctx.Request.SetBody(data)
	openPrintHQAs(mock, hubClient, openPrintHQSecret)
}

func openPrintHQAs(mock *mocks.MockAutheliaCtx, id, secret string) {
	mock.Ctx.Request.Header.Set(fasthttp.HeaderAuthorization, "Basic "+base64.StdEncoding.EncodeToString([]byte(id+":"+secret)))
}

func TestOpenPrintHQComputerIsSignedInForTheHub(t *testing.T) {
	mock := mocks.NewMockAutheliaCtx(t)
	defer mock.Close()

	now := mock.Ctx.GetClock().Now()
	connected := now.Add(-400 * 24 * time.Hour).Unix()

	openPrintHQHub(t, mock, bodyComputerSession{Username: "james", Since: connected})
	mock.UserProviderMock.EXPECT().GetDetails("james").Return(&authentication.UserDetails{Username: "james", Groups: []string{"users"}}, nil)

	codes = newCodeBook()
	openPrintHQHasNone(mock, "james")

	ComputerSessionPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())

	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)

	assert.Equal(t, "james", s.Username)
	assert.Equal(t, []string{"users"}, s.Groups)
	assert.True(t, s.KeepMeLoggedIn)
	assert.Equal(t, now.Unix(), s.ComputerSince)
	assert.Equal(t, now.Unix(), s.LastActivity)
	assert.Equal(t, connected, s.FirstFactorAuthnTimestamp)
	assert.Equal(t, authentication.OneFactor, s.AuthenticationLevel(false))
}

func TestOpenPrintHQComputerIsRefused(t *testing.T) {
	good := bodyComputerSession{Username: "james", Since: 1}

	testCases := []struct {
		name   string
		body   any
		change func(mock *mocks.MockAutheliaCtx)
	}{
		{"ShouldRefuseNoSecret", good, func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Del(fasthttp.HeaderAuthorization) }},
		{"ShouldRefuseAnEmptySecret", good, func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, hubClient, "") }},
		{"ShouldRefuseAWrongSecret", good, func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, hubClient, "another") }},
		{"ShouldRefuseAnotherClient", good, func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, hubClient+"-models", openPrintHQSecret) }},
		{"ShouldRefuseAClientWithoutSecret", good, func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, "shop", "") }},
		{"ShouldRefuseWithoutClients", good, func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Configuration.IdentityProviders.OIDC = nil }},
		{"ShouldRefuseFromOutside", good, func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Set("X-Forwarded-For", "192.0.2.1") }},
		{"ShouldRefuseFromAPage", good, func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Set("Origin", "https://hub.example.com") }},
		{"ShouldRefuseNoName", bodyComputerSession{Since: 1}, func(mock *mocks.MockAutheliaCtx) {}},
		{"ShouldRefuseNoTime", bodyComputerSession{Username: "james"}, func(mock *mocks.MockAutheliaCtx) {}},
		{"ShouldRefuseALaterTime", bodyComputerSession{Username: "james", Since: 1 << 40}, func(mock *mocks.MockAutheliaCtx) {}},
		{"ShouldRefuseSomebodyRemoved", good, func(mock *mocks.MockAutheliaCtx) {
			mock.UserProviderMock.EXPECT().GetDetails("james").Return(nil, errors.New("no such user"))
		}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mock := mocks.NewMockAutheliaCtx(t)
			defer mock.Close()

			openPrintHQHub(t, mock, tc.body)
			tc.change(mock)
			ComputerSessionPOST(mock.Ctx)
			assert.Equal(t, fasthttp.StatusForbidden, mock.Ctx.Response.StatusCode())

			s, err := mock.Ctx.GetSession()
			require.NoError(t, err)
			assert.Equal(t, "", s.Username)
		})
	}
}
