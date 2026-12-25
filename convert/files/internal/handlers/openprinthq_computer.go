// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/authorization"
	"github.com/authelia/authelia/v4/internal/middlewares"
	"github.com/authelia/authelia/v4/internal/session"
)

// A connected computer (OpenPrintHQ for the desktop) stays signed in until somebody disconnects it. When a person allows
// one, right after typing their password, the hub asks for a grant with that person's own session. Later it trades the
// grant for a new session whenever the app's window needs one. The hub keeps the grant and throws it away when the
// computer is disconnected; the app never sees it. A grant names one person and works for nobody else.

// computerGrantFresh is how long ago the password may have been typed for a grant.
const computerGrantFresh = 10 * time.Minute

type computerGrant struct {
	Username string                                        `json:"u"`
	First    int64                                         `json:"f"`
	Second   int64                                         `json:"s,omitempty"`
	Methods  authorization.AuthenticationMethodsReferences `json:"m"`
	ID       []byte                                        `json:"i"`
}

type bodyComputerGrant struct {
	Grant string `json:"grant"`
}

var errComputerGrant = errors.New("the grant was not made here")

func computerGrantMAC(secret, payload string) []byte {
	key := sha256.Sum256([]byte("openprinthq computer grant\x00" + secret))
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(payload))

	return mac.Sum(nil)
}

func (g computerGrant) seal(secret string) (sealed string, err error) {
	data, err := json.Marshal(g)
	if err != nil {
		return "", err
	}

	payload := base64.RawURLEncoding.EncodeToString(data)

	return payload + "." + base64.RawURLEncoding.EncodeToString(computerGrantMAC(secret, payload)), nil
}

func openComputerGrant(secret, sealed string) (g computerGrant, err error) {
	payload, sum, found := strings.Cut(sealed, ".")
	if !found || secret == "" {
		return g, errComputerGrant
	}

	mac, err := base64.RawURLEncoding.DecodeString(sum)
	if err != nil || !hmac.Equal(mac, computerGrantMAC(secret, payload)) {
		return g, errComputerGrant
	}

	data, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return g, errComputerGrant
	}

	if err = json.Unmarshal(data, &g); err != nil || g.Username == "" {
		return g, errComputerGrant
	}

	return g, nil
}

// fromInside is whether the hub itself asks, over the installation's own network. Whatever comes from outside came
// through the proxy, which says for whom it asks.
func fromInside(ctx *middlewares.AutheliaCtx) bool {
	return len(ctx.Request.Header.Peek("X-Forwarded-For")) == 0 && len(ctx.Request.Header.Peek("X-Real-IP")) == 0 &&
		len(ctx.Request.Header.Peek("Forwarded")) == 0 && len(ctx.Request.Header.Peek("Origin")) == 0
}

func computerFailed(ctx *middlewares.AutheliaCtx, err error) {
	ctx.Logger.WithError(err).Error("A connected computer could not be signed in")
	ctx.ReplyStatusCode(fasthttp.StatusInternalServerError)
}

// ComputerGrantPOST gives a grant for the person whose session asks.
func ComputerGrantPOST(ctx *middlewares.AutheliaCtx) {
	if !fromInside(ctx) {
		ctx.ReplyForbidden()

		return
	}

	provider, err := ctx.GetSessionProvider()
	if err != nil {
		ctx.Logger.WithError(err).Error("Computer grant: no session provider")
		ctx.ReplyForbidden()

		return
	}

	s, err := provider.GetSession(ctx.RequestCtx)
	if err != nil || s.IsAnonymous() {
		ctx.ReplyUnauthorized()

		return
	}

	// A computer's own session can't connect the next one: its password was typed long ago.
	if s.ComputerSince != 0 || ctx.GetClock().Now().Sub(time.Unix(s.FirstFactorAuthnTimestamp, 0)) > computerGrantFresh {
		ctx.ReplyForbidden()

		return
	}

	g := computerGrant{Username: s.Username, First: s.FirstFactorAuthnTimestamp, Second: s.SecondFactorAuthnTimestamp,
		Methods: s.AuthenticationMethodRefs, ID: make([]byte, 16)}
	if _, err = rand.Read(g.ID); err != nil {
		computerFailed(ctx, err)

		return
	}

	sealed, err := g.seal(ctx.Configuration.Session.Secret)
	if err != nil {
		computerFailed(ctx, err)

		return
	}

	ctx.Logger.Infof("Gave a computer grant for user '%s'", s.Username)

	if err = ctx.SetJSONBody(bodyComputerGrant{Grant: sealed}); err != nil {
		computerFailed(ctx, err)
	}
}

// ComputerSessionPOST trades a grant for a new session. The answer carries its cookie.
func ComputerSessionPOST(ctx *middlewares.AutheliaCtx) {
	if !fromInside(ctx) {
		ctx.ReplyForbidden()

		return
	}

	var body bodyComputerGrant
	if err := ctx.ParseBody(&body); err != nil {
		ctx.ReplyForbidden()

		return
	}

	g, err := openComputerGrant(ctx.Configuration.Session.Secret, body.Grant)
	if err != nil {
		ctx.Logger.WithError(err).Warn("Refused a computer grant")
		ctx.ReplyForbidden()

		return
	}

	// Somebody who was removed or turned off since is not signed in by an old grant.
	details, err := ctx.Providers.UserProvider.GetDetails(g.Username)
	if err != nil || details == nil {
		ctx.Logger.WithError(err).Warnf("Refused a computer grant: no user '%s'", g.Username)
		ctx.ReplyForbidden()

		return
	}

	provider, err := ctx.GetSessionProvider()
	if err != nil {
		computerFailed(ctx, err)

		return
	}

	if err = startSession(ctx, provider, newComputerSession(provider, g, details, ctx.GetClock().Now())); err != nil {
		computerFailed(ctx, err)

		return
	}

	ctx.Logger.Infof("Signed a connected computer in as user '%s'", details.Username)
	ctx.ReplyOK()
}

// newComputerSession is a kept session that counts its 30 days from now, while the password stays as old as it is: the
// steps that ask for it again still do, and a new password ends the session.
func newComputerSession(provider *session.Session, g computerGrant, details *authentication.UserDetails, now time.Time) session.UserSession {
	s := provider.NewDefaultUserSession()
	s.Username, s.DisplayName, s.Groups, s.Emails = details.Username, details.DisplayName, details.Groups, details.Emails
	s.KeepMeLoggedIn = true
	s.FirstFactorAuthnTimestamp, s.SecondFactorAuthnTimestamp = g.First, g.Second
	s.AuthenticationMethodRefs = g.Methods
	s.LastActivity, s.ComputerSince = now.Unix(), now.Unix()

	return s
}

// startSession begins a session of its own, as signing in with a password does.
func startSession(ctx *middlewares.AutheliaCtx, provider *session.Session, s session.UserSession) (err error) {
	if err = provider.SaveSession(ctx.RequestCtx, provider.NewDefaultUserSession()); err != nil {
		return err
	}

	if err = provider.RegenerateSession(ctx.RequestCtx); err != nil {
		return err
	}

	if err = provider.UpdateExpiration(ctx.RequestCtx, provider.Config.RememberMe); err != nil {
		return err
	}

	if ctx.Configuration.AuthenticationBackend.RefreshInterval.Update() {
		s.RefreshTTL = ctx.GetClock().Now().Add(ctx.Configuration.AuthenticationBackend.RefreshInterval.Value())
	}

	return provider.SaveSession(ctx.RequestCtx, s)
}
