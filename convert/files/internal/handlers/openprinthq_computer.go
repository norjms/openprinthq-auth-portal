// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"errors"
	"time"

	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authentication"
	"github.com/authelia/authelia/v4/internal/configuration/schema"
	"github.com/authelia/authelia/v4/internal/middlewares"
	"github.com/authelia/authelia/v4/internal/model"
	"github.com/authelia/authelia/v4/internal/session"
)

// A connected computer (OpenPrintHQ for the desktop) stays signed in until somebody disconnects it. Its key stands for the
// person who allowed it, and the hub judges that key. Whenever the app's window needs a session, the hub asks for one here
// for that person, as itself: with the client secret it signs people in with, over the installation's own network.

// hubClient is the hub's OpenID Connect client, as the OpenPrintHQ installer writes it. No other client can ask.
const hubClient = "artisanhub"

type bodyComputerSession struct {
	Username string `json:"username"`

	// Since is when this session counts as signed in from, in Unix time: when the computer was connected.
	Since int64 `json:"since"`
}

// fromHub is whether the hub itself asks. Whatever comes from outside came through the proxy, which says for whom it asks.
func fromHub(ctx *middlewares.AutheliaCtx) bool {
	for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "Origin"} {
		if len(ctx.Request.Header.Peek(name)) != 0 {
			return false
		}
	}

	authz := model.NewAuthorization()
	if err := authz.ParseBytes(ctx.Request.Header.Peek(fasthttp.HeaderAuthorization)); err != nil || authz.Scheme() != model.AuthorizationSchemeBasic {
		return false
	}

	id, secret := authz.Basic()

	return id == hubClient && secret != "" && isClientSecret(ctx.Configuration.IdentityProviders.OIDC, id, secret)
}

func isClientSecret(config *schema.IdentityProvidersOpenIDConnect, id, secret string) bool {
	if config == nil {
		return false
	}

	for _, client := range config.Clients {
		if client.ID == id {
			return client.Secret.Valid() && client.Secret.Match(secret)
		}
	}

	return false
}

func computerFailed(ctx *middlewares.AutheliaCtx, err error) {
	ctx.Logger.WithError(err).Error("A connected computer could not be signed in")
	ctx.ReplyStatusCode(fasthttp.StatusInternalServerError)
}

// ComputerSessionPOST begins a session for the person a connected computer's key stands for. The answer carries its cookie.
func ComputerSessionPOST(ctx *middlewares.AutheliaCtx) {
	if !fromHub(ctx) {
		ctx.ReplyForbidden()

		return
	}

	now := ctx.GetClock().Now()

	var body bodyComputerSession
	if err := ctx.ParseBody(&body); err != nil || body.Username == "" || body.Since <= 0 || body.Since > now.Add(time.Minute).Unix() {
		ctx.ReplyForbidden()

		return
	}

	// Somebody who was removed or turned off since is not signed in.
	details, err := ctx.Providers.UserProvider.GetDetails(body.Username)
	if err == nil && details == nil {
		err = errors.New("no such user")
	}

	if err != nil {
		ctx.Logger.WithError(err).Warnf("Refused a connected computer of user '%s'", body.Username)
		ctx.ReplyForbidden()

		return
	}

	provider, err := ctx.GetSessionProvider()
	if err != nil {
		computerFailed(ctx, err)

		return
	}

	s := newComputerSession(provider, details, body.Since, now)

	// With two-factor sign-in on too: the computer has its key, and nobody is at a sign-in page to type a code.
	if asksForCode(ctx, details.Username) {
		s.SetTwoFactorTOTP(time.Unix(body.Since, 0))
		s.LastActivity = now.Unix()
	}

	if err = startSession(ctx, provider, s); err != nil {
		computerFailed(ctx, err)

		return
	}

	ctx.Logger.Infof("Signed a connected computer in as user '%s'", details.Username)
	ctx.ReplyOK()
}

// newComputerSession is a kept session that counts its 30 days from now, while the password stays as old as it is: the
// steps that ask for it again still do.
func newComputerSession(provider *session.Session, details *authentication.UserDetails, since int64, now time.Time) session.UserSession {
	s := provider.NewDefaultUserSession()
	s.SetOneFactorPassword(time.Unix(since, 0), details, true)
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
