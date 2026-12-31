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
	"go.uber.org/mock/gomock"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/authorization"
	"github.com/authelia/authelia/v4/internal/middlewares"
	"github.com/authelia/authelia/v4/internal/mocks"
	"github.com/authelia/authelia/v4/internal/model"
	"github.com/authelia/authelia/v4/internal/storage"
)

var riley = &authentication.UserDetails{Username: "riley", DisplayName: "Riley Chen", Groups: []string{"hub-users"}}

func openPrintHQCodes(t *testing.T) *mocks.MockAutheliaCtx {
	codes = newCodeBook()

	mock := mocks.NewMockAutheliaCtx(t)
	t.Cleanup(mock.Close)

	return mock
}

func openPrintHQHas(mock *mocks.MockAutheliaCtx, username string) {
	mock.StorageMock.EXPECT().LoadTOTPConfiguration(gomock.Any(), username).Return(&model.TOTPConfiguration{Username: username}, nil).AnyTimes()
}

func openPrintHQHasNone(mock *mocks.MockAutheliaCtx, username string) {
	mock.StorageMock.EXPECT().LoadTOTPConfiguration(gomock.Any(), username).Return(nil, storage.ErrNoTOTPConfiguration).AnyTimes()
}

func openPrintHQSignedIn(t *testing.T, mock *mocks.MockAutheliaCtx) {
	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)

	s.SetOneFactorPassword(time.Now(), riley, false)
	require.NoError(t, mock.Ctx.SaveSession(s))
}

func openPrintHQLevel(t *testing.T, mock *mocks.MockAutheliaCtx) authentication.Level {
	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)

	return s.AuthenticationLevel(false)
}

func TestOpenPrintHQTwoFactorIsAskedOfWhoTurnedItOn(t *testing.T) {
	mock := openPrintHQCodes(t)
	openPrintHQHas(mock, "riley")
	openPrintHQHasNone(mock, "sam")

	assert.Equal(t, authorization.TwoFactor, levelFor(mock.Ctx, "riley", authorization.OneFactor))
	assert.Equal(t, authorization.OneFactor, levelFor(mock.Ctx, "sam", authorization.OneFactor))
	assert.Equal(t, authorization.OneFactor, levelFor(mock.Ctx, "", authorization.OneFactor))

	// What nobody may open stays shut, and what is open to everyone stays open.
	assert.Equal(t, authorization.Denied, levelFor(mock.Ctx, "riley", authorization.Denied))
	assert.Equal(t, authorization.Bypass, levelFor(mock.Ctx, "riley", authorization.Bypass))
}

func TestOpenPrintHQTwoFactorIsAskedWhenTheStorageCannotSay(t *testing.T) {
	mock := openPrintHQCodes(t)
	mock.StorageMock.EXPECT().LoadTOTPConfiguration(gomock.Any(), gomock.Any()).Return(nil, errors.New("disk")).AnyTimes()

	assert.True(t, asksForCode(mock.Ctx, "riley"))

	// Someone it knew a moment ago stays as they were.
	codes.remember("sam", false, mock.Ctx.GetClock().Now().Add(-time.Second))
	assert.False(t, asksForCode(mock.Ctx, "sam"))
}

func TestOpenPrintHQTwoFactorSeesAChangeMadeElsewhere(t *testing.T) {
	mock := openPrintHQCodes(t)
	openPrintHQHasNone(mock, "riley")

	now := mock.Ctx.GetClock().Now()

	codes.remember("riley", true, now.Add(time.Second))
	assert.True(t, asksForCode(mock.Ctx, "riley"))

	codes.remember("riley", true, now)
	assert.False(t, asksForCode(mock.Ctx, "riley"))
}

func TestOpenPrintHQTwoFactorAfterThePassword(t *testing.T) {
	const target = "https://bypass.example.com/"

	mock := openPrintHQCodes(t)
	openPrintHQHas(mock, "riley")
	openPrintHQHasNone(mock, "sam")

	Handle1FAResponse(mock.Ctx, target, fasthttp.MethodGet, "riley", nil)
	assert.JSONEq(t, `{"status":"OK"}`, string(mock.Ctx.Response.Body()))

	Handle1FAResponse(mock.Ctx, "", fasthttp.MethodGet, "riley", nil)
	assert.JSONEq(t, `{"status":"OK"}`, string(mock.Ctx.Response.Body()))

	Handle1FAResponse(mock.Ctx, target, fasthttp.MethodGet, "sam", nil)
	assert.JSONEq(t, `{"status":"OK","data":{"redirect":"`+target+`"}}`, string(mock.Ctx.Response.Body()))
}

func TestOpenPrintHQTwoFactorIsSetUpByTheHub(t *testing.T) {
	mock := openPrintHQCodes(t)
	now := mock.Ctx.GetClock().Now()
	key := model.TOTPConfiguration{Username: "riley", Issuer: "Authelia", Algorithm: "SHA1", Digits: 6, Period: 30, Secret: []byte("KEY")}

	openPrintHQSignedIn(t, mock)
	mock.UserProviderMock.EXPECT().GetDetails("Riley").Return(riley, nil).AnyTimes()
	mock.StorageMock.EXPECT().LoadTOTPConfiguration(gomock.Any(), "riley").Return(nil, storage.ErrNoTOTPConfiguration).AnyTimes()
	mock.TOTPMock.EXPECT().Generate(gomock.Any(), "riley").Return(&key, nil)

	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley"})
	TwoFactorStartPOST(mock.Ctx)
	require.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())

	var answer struct{ Data twoFactorApp }
	require.NoError(t, json.Unmarshal(mock.Ctx.Response.Body(), &answer))
	assert.Equal(t, "KEY", answer.Data.Key)
	assert.Contains(t, answer.Data.URI, "otpauth://totp/OpenPrintHQ:riley?")
	assert.False(t, asksForCode(mock.Ctx, "riley"), "nothing changes before the first code")

	first := string(mock.Ctx.Response.Body())
	TwoFactorStartPOST(mock.Ctx)
	assert.Equal(t, first, string(mock.Ctx.Response.Body()), "the page loaded again shows the same key")

	mock.TOTPMock.EXPECT().Validate(gomock.Any(), "111111", gomock.Any()).Return(false, uint64(0), nil)
	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley", Code: "111111"})
	TwoFactorConfirmPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusUnprocessableEntity, mock.Ctx.Response.StatusCode())
	assert.Equal(t, authentication.OneFactor, openPrintHQLevel(t, mock))

	mock.TOTPMock.EXPECT().Validate(gomock.Any(), "222222", gomock.Any()).Return(true, uint64(5), nil)
	mock.StorageMock.EXPECT().ExistsTOTPHistory(gomock.Any(), "riley", uint64(150)).Return(false, nil)
	mock.StorageMock.EXPECT().SaveTOTPHistory(gomock.Any(), "riley", uint64(150)).Return(nil)
	mock.StorageMock.EXPECT().SaveTOTPConfiguration(gomock.Any(), gomock.Any()).DoAndReturn(func(_ any, config model.TOTPConfiguration) error {
		assert.Equal(t, "riley", config.Username)
		assert.WithinDuration(t, now, config.CreatedAt, time.Minute)

		return nil
	})
	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley", Code: "222222"})
	mock.Ctx.Response.Reset()
	TwoFactorConfirmPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())
	assert.True(t, asksForCode(mock.Ctx, "riley"))
	assert.Equal(t, authentication.TwoFactor, openPrintHQLevel(t, mock), "who set it up isn't asked again")

	// The key was for one use.
	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley", Code: "222222"})
	TwoFactorConfirmPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusGone, mock.Ctx.Response.StatusCode())

	mock.StorageMock.EXPECT().DeleteTOTPConfiguration(gomock.Any(), "riley").Return(nil)
	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley"})
	mock.Ctx.Response.Reset()
	TwoFactorOffPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())
	assert.False(t, asksForCode(mock.Ctx, "riley"))

	// On again right away, in the same 30 seconds as a code of the app before.
	openPrintHQHasNone(mock, "riley")
	mock.TOTPMock.EXPECT().Generate(gomock.Any(), "riley").Return(&model.TOTPConfiguration{Username: "riley", Issuer: "Authelia", Period: 30, Digits: 6, Secret: []byte("JBSWY3DP")}, nil)
	TwoFactorStartPOST(mock.Ctx)
	mock.TOTPMock.EXPECT().Validate(gomock.Any(), "333333", gomock.Any()).Return(true, uint64(5), nil)
	mock.StorageMock.EXPECT().ExistsTOTPHistory(gomock.Any(), "riley", uint64(150)).Return(true, nil)
	mock.StorageMock.EXPECT().SaveTOTPConfiguration(gomock.Any(), gomock.Any()).Return(nil)
	openPrintHQHub(t, mock, bodyTwoFactor{Username: "Riley", Code: "333333"})
	mock.Ctx.Response.Reset()
	TwoFactorConfirmPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusOK, mock.Ctx.Response.StatusCode())
	assert.True(t, asksForCode(mock.Ctx, "riley"))
}

func TestOpenPrintHQTwoFactorIsNotSetUpTwice(t *testing.T) {
	mock := openPrintHQCodes(t)
	openPrintHQHas(mock, "riley")
	mock.UserProviderMock.EXPECT().GetDetails("riley").Return(riley, nil)

	openPrintHQHub(t, mock, bodyTwoFactor{Username: "riley"})
	TwoFactorStartPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusConflict, mock.Ctx.Response.StatusCode())
}

func TestOpenPrintHQTwoFactorWaitsTenMinutesAndTenTries(t *testing.T) {
	book, now := newCodeBook(), time.Unix(1_800_000_000, 0)
	add := func() { book.add("riley", codeApp{until: now.Add(codePending)}, now) }

	add()
	assert.NotNil(t, book.app("riley", now.Add(codePending-time.Second)))
	assert.Nil(t, book.app("riley", now.Add(codePending)))

	add()

	for range codeTries {
		assert.NotNil(t, book.app("riley", now))
	}

	assert.Nil(t, book.app("riley", now))
	assert.Nil(t, book.app("sam", now))
}

func TestOpenPrintHQTwoFactorStopsGuessing(t *testing.T) {
	book, now := newCodeBook(), time.Unix(1_800_000_000, 0)

	for range codeTries {
		assert.Zero(t, book.try("riley", now))
	}

	assert.Equal(t, codeWindow-time.Minute, book.try("riley", now.Add(time.Minute)))
	assert.Zero(t, book.try("sam", now))
	assert.Zero(t, book.try("riley", now.Add(codeWindow)))

	for range codeTries {
		book.right("riley")
		assert.Zero(t, book.try("riley", now))
	}

	mock := openPrintHQCodes(t)
	openPrintHQSignedIn(t, mock)
	mock.StorageMock.EXPECT().LoadTOTPConfiguration(gomock.Any(), "riley").Return(&model.TOTPConfiguration{Username: "riley", Digits: 6, Period: 30}, nil).AnyTimes()

	for range codeTries {
		codes.try("riley", mock.Ctx.GetClock().Now())
	}

	// Not even looked at: the check has no answer ready in this test.
	mock.Ctx.Request.SetBodyString(`{"token":"123456"}`)
	TimeBasedOneTimePasswordPOST(mock.Ctx)
	assert.Equal(t, fasthttp.StatusTooManyRequests, mock.Ctx.Response.StatusCode())
	assert.Equal(t, authentication.OneFactor, openPrintHQLevel(t, mock))
}

func TestOpenPrintHQTwoFactorAnswersOnlyTheHub(t *testing.T) {
	for name, handler := range map[string]middlewares.RequestHandler{
		"People": TwoFactorPeoplePOST, "Start": TwoFactorStartPOST, "Confirm": TwoFactorConfirmPOST, "Off": TwoFactorOffPOST,
	} {
		for who, change := range map[string]func(mock *mocks.MockAutheliaCtx){
			"NoSecret":      func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Del(fasthttp.HeaderAuthorization) },
			"WrongSecret":   func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, hubClient, "another") },
			"AnotherClient": func(mock *mocks.MockAutheliaCtx) { openPrintHQAs(mock, hubClient+"-models", openPrintHQSecret) },
			"FromOutside":   func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Set("X-Forwarded-For", "192.0.2.1") },
			"FromAPage":     func(mock *mocks.MockAutheliaCtx) { mock.Ctx.Request.Header.Set("Origin", "https://hub.example.com") },
		} {
			t.Run(name+who, func(t *testing.T) {
				mock := openPrintHQCodes(t)
				openPrintHQSignedIn(t, mock)
				openPrintHQHub(t, mock, bodyTwoFactor{Username: "riley", Code: "123456"})
				change(mock)
				handler(mock.Ctx)
				assert.Equal(t, fasthttp.StatusForbidden, mock.Ctx.Response.StatusCode())
			})
		}
	}
}

func TestOpenPrintHQTwoFactorSaysWhoHasIt(t *testing.T) {
	mock := openPrintHQCodes(t)
	since := time.Unix(1_800_000_000, 0)

	mock.StorageMock.EXPECT().LoadTOTPConfigurations(gomock.Any(), 100, 0).Return([]model.TOTPConfiguration{{Username: "riley", CreatedAt: since, Secret: []byte("KEY")}}, nil)
	openPrintHQHub(t, mock, map[string]string{})
	TwoFactorPeoplePOST(mock.Ctx)
	assert.JSONEq(t, `{"status":"OK","data":{"people":[{"username":"riley","since":1800000000}]}}`, string(mock.Ctx.Response.Body()))
}

func TestOpenPrintHQTwoFactorAConnectedComputerIsNotAsked(t *testing.T) {
	mock := openPrintHQCodes(t)
	openPrintHQHas(mock, "riley")
	mock.UserProviderMock.EXPECT().GetDetails("riley").Return(riley, nil)

	connected := mock.Ctx.GetClock().Now().Add(-24 * time.Hour).Unix()
	openPrintHQHub(t, mock, bodyComputerSession{Username: "riley", Since: connected})
	ComputerSessionPOST(mock.Ctx)

	s, err := mock.Ctx.GetSession()
	require.NoError(t, err)
	assert.Equal(t, authentication.TwoFactor, s.AuthenticationLevel(false))
	assert.Equal(t, connected, s.FirstFactorAuthnTimestamp)
	assert.Equal(t, mock.Ctx.GetClock().Now().Unix(), s.LastActivity)
}
