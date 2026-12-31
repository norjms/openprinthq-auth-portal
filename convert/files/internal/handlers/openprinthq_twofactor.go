// OpenPrintHQ's addition to Authelia, copied in by convert/convert.py (openprinthq-auth-portal).
//
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/valyala/fasthttp"

	"github.com/authelia/authelia/v4/internal/authorization"
	"github.com/authelia/authelia/v4/internal/configuration/schema"
	"github.com/authelia/authelia/v4/internal/middlewares"
	"github.com/authelia/authelia/v4/internal/model"
	"github.com/authelia/authelia/v4/internal/storage"
)

// Two-factor sign-in, for each person who turned it on. In Authelia a rule says which pages ask for a second factor, of
// everyone. Here a person decides it for their own login, on the hub's page (/account/two-factor), and from then on
// everything that asks for a sign-in asks that person for a code too, whatever the rules say. Everyone else signs in as
// before. The codes themselves are Authelia's: its time-based one-time passwords, its storage and its check.
//
// The hub's page does the setting up, so these calls answer only the hub (fromHub). Authelia's own pages for adding and
// removing an app are off: they would let somebody who only has the password do it.

const (
	// codeRemembered is how long an answer from the storage does. Forward auth is asked about every request.
	codeRemembered = 5 * time.Second

	// codePending is how long somebody has to type the first code of an app they are adding.
	codePending = 10 * time.Minute

	// codeTries wrong codes in codeWindow, and no code of that person is looked at until the window is over.
	codeTries  = 10
	codeWindow = 15 * time.Minute
)

type codeAnswer struct {
	on    bool
	until time.Time
}

type codeCount struct {
	tries int
	until time.Time
}

type codeApp struct {
	config model.TOTPConfiguration
	tries  int
	until  time.Time
}

// codeBook is what this process knows about people's codes. Whether somebody has one is in the storage.
type codeBook struct {
	mu      sync.Mutex
	answers map[string]codeAnswer
	counts  map[string]codeCount
	apps    map[string]codeApp
}

var codes = newCodeBook()

func newCodeBook() *codeBook {
	return &codeBook{answers: map[string]codeAnswer{}, counts: map[string]codeCount{}, apps: map[string]codeApp{}}
}

func (b *codeBook) answer(username string) (answer codeAnswer, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	answer, known = b.answers[username]

	return answer, known
}

func (b *codeBook) remember(username string, on bool, until time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.answers) > 10000 {
		b.answers = map[string]codeAnswer{}
	}

	b.answers[username] = codeAnswer{on: on, until: until}
}

// try counts a code somebody typed. With too many before it, it says how long to wait and the code is not looked at.
func (b *codeBook) try(username string, now time.Time) (wait time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()

	count := b.counts[username]
	if !now.Before(count.until) {
		count = codeCount{until: now.Add(codeWindow)}
	}

	if count.tries >= codeTries {
		return count.until.Sub(now)
	}

	count.tries++
	b.counts[username] = count

	return 0
}

func (b *codeBook) right(username string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	delete(b.counts, username)
}

func (b *codeBook) add(username string, app codeApp, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for name, old := range b.apps {
		if !now.Before(old.until) {
			delete(b.apps, name)
		}
	}

	b.apps[username] = app
}

// waiting is the key this person was shown a moment ago, so that loading the page again shows the same one.
func (b *codeBook) waiting(username string, now time.Time) (config *model.TOTPConfiguration) {
	b.mu.Lock()
	defer b.mu.Unlock()

	app, ok := b.apps[username]
	if !ok || !now.Before(app.until.Add(-codePending/2)) || app.tries >= codeTries {
		return nil
	}

	return &app.config
}

// app is the one this person is adding, for one more try at its first code.
func (b *codeBook) app(username string, now time.Time) (config *model.TOTPConfiguration) {
	b.mu.Lock()
	defer b.mu.Unlock()

	app, ok := b.apps[username]
	if !ok || !now.Before(app.until) || app.tries >= codeTries {
		delete(b.apps, username)

		return nil
	}

	app.tries++
	b.apps[username] = app

	return &app.config
}

func (b *codeBook) forgetApp(username string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	delete(b.apps, username)
}

// asksForCode is whether this person turned two-factor sign-in on.
func asksForCode(ctx AuthzContext, username string) bool {
	if username == "" || ctx.GetConfiguration().TOTP.Disable {
		return false
	}

	now := ctx.GetClock().Now()

	last, known := codes.answer(username)
	if known && now.Before(last.until) {
		return last.on
	}

	_, err := ctx.GetProviders().StorageProvider.LoadTOTPConfiguration(ctx, username)

	switch {
	case err == nil, errors.Is(err, storage.ErrNoTOTPConfiguration):
		codes.remember(username, err == nil, now.Add(codeRemembered))

		return err == nil
	default:
		// Never in with the password alone because the storage could not say.
		ctx.GetLogger().WithError(err).Errorf("Could not read whether user '%s' has two-factor sign-in on", username)

		return !known || last.on
	}
}

// levelFor is the level somebody needs where the rules ask for a sign-in: with two-factor sign-in on, both factors.
func levelFor(ctx AuthzContext, username string, level authorization.Level) authorization.Level {
	if level == authorization.OneFactor && asksForCode(ctx, username) {
		return authorization.TwoFactor
	}

	return level
}

// tooManyCodes counts a code and refuses it when this person's login had too many wrong ones.
func tooManyCodes(ctx *middlewares.AutheliaCtx, username string) bool {
	wait := codes.try(username, ctx.GetClock().Now())
	if wait == 0 {
		return false
	}

	ctx.GetLogger().Warnf("Too many wrong codes for user '%s'", username)
	middlewares.HandlerRateLimitAPI(ctx, wait)

	return true
}

type bodyTwoFactor struct {
	Username string `json:"username"`
	Code     string `json:"code"`
}

type twoFactorPerson struct {
	Username string `json:"username"`
	Since    int64  `json:"since"`
}

type twoFactorPeople struct {
	People []twoFactorPerson `json:"people"`
}

type twoFactorApp struct {
	Key string `json:"key"`
	URI string `json:"uri"`
}

func twoFactorFailed(ctx *middlewares.AutheliaCtx, err error) {
	ctx.Logger.WithError(err).Error("Two-factor sign-in: the storage did not take or give what was asked")
	ctx.ReplyStatusCode(fasthttp.StatusInternalServerError)
}

// twoFactorBody is what the hub asks and for whom. Everyone else, and a call without a name, is refused here.
func twoFactorBody(ctx *middlewares.AutheliaCtx) (body bodyTwoFactor, ok bool) {
	if !fromHub(ctx) || ctx.Configuration.TOTP.Disable {
		ctx.ReplyForbidden()

		return body, false
	}

	if err := ctx.ParseBody(&body); err != nil || body.Username == "" {
		ctx.ReplyForbidden()

		return body, false
	}

	return body, true
}

// TwoFactorPeoplePOST says who has two-factor sign-in on, and since when.
func TwoFactorPeoplePOST(ctx *middlewares.AutheliaCtx) {
	if !fromHub(ctx) {
		ctx.ReplyForbidden()

		return
	}

	const page = 100

	answer := twoFactorPeople{People: []twoFactorPerson{}}

	for n := 0; !ctx.Configuration.TOTP.Disable; n++ {
		configs, err := ctx.Providers.StorageProvider.LoadTOTPConfigurations(ctx, page, n)
		if err != nil {
			twoFactorFailed(ctx, err)

			return
		}

		for _, config := range configs {
			answer.People = append(answer.People, twoFactorPerson{Username: config.Username, Since: config.CreatedAt.Unix()})
		}

		if len(configs) < page {
			break
		}
	}

	if err := ctx.SetJSONBody(answer); err != nil {
		twoFactorFailed(ctx, err)
	}
}

// TwoFactorStartPOST makes a new key for somebody's authenticator app. Nothing changes for them until TwoFactorConfirmPOST.
func TwoFactorStartPOST(ctx *middlewares.AutheliaCtx) {
	body, ok := twoFactorBody(ctx)
	if !ok {
		return
	}

	details, err := ctx.Providers.UserProvider.GetDetails(body.Username)
	if err != nil || details == nil {
		ctx.Logger.WithError(err).Warnf("Refused two-factor sign-in for user '%s'", body.Username)
		ctx.ReplyForbidden()

		return
	}

	switch _, err = ctx.Providers.StorageProvider.LoadTOTPConfiguration(ctx, details.Username); {
	case err == nil:
		ctx.ReplyStatusCode(fasthttp.StatusConflict)

		return
	case !errors.Is(err, storage.ErrNoTOTPConfiguration):
		twoFactorFailed(ctx, err)

		return
	}

	now := ctx.GetClock().Now()

	config := codes.waiting(details.Username, now)
	if config == nil {
		if config, err = ctx.Providers.TOTP.Generate(ctx, details.Username); err != nil {
			twoFactorFailed(ctx, err)

			return
		}

		// The name the app shows, unless the configuration gives one.
		if config.Issuer == schema.DefaultTOTPConfiguration.Issuer {
			config.Issuer = "OpenPrintHQ"
		}

		codes.add(details.Username, codeApp{config: *config, until: now.Add(codePending)}, now)
	}

	if err = ctx.SetJSONBody(twoFactorApp{Key: string(config.Secret), URI: config.URI()}); err != nil {
		twoFactorFailed(ctx, err)
	}
}

// TwoFactorConfirmPOST turns two-factor sign-in on once the app shows a right code. A wrong code is answered 422, and 410
// when there is no key waiting: it is started again. The session the hub sends along has shown both factors by this.
func TwoFactorConfirmPOST(ctx *middlewares.AutheliaCtx) {
	body, ok := twoFactorBody(ctx)
	if !ok {
		return
	}

	now := ctx.GetClock().Now()

	details, err := ctx.Providers.UserProvider.GetDetails(body.Username)
	if err != nil || details == nil {
		ctx.ReplyForbidden()

		return
	}

	username := details.Username

	config := codes.app(username, now)
	if config == nil {
		ctx.ReplyStatusCode(fasthttp.StatusGone)

		return
	}

	valid, step, err := ctx.Providers.TOTP.Validate(ctx, body.Code, config)
	if err != nil || !valid {
		ctx.ReplyStatusCode(fasthttp.StatusUnprocessableEntity)

		return
	}

	// This code is used: the next sign-in takes the next one. The storage has one line for these 30 seconds, and it is there
	// already when this person signed in with a code of an earlier app just now.
	step *= uint64(config.Period)

	used, err := ctx.Providers.StorageProvider.ExistsTOTPHistory(ctx, username, step)
	if err == nil && !used {
		err = ctx.Providers.StorageProvider.SaveTOTPHistory(ctx, username, step)
	}

	if err != nil {
		twoFactorFailed(ctx, err)

		return
	}

	config.CreatedAt = now

	if err = ctx.Providers.StorageProvider.SaveTOTPConfiguration(ctx, *config); err != nil {
		twoFactorFailed(ctx, err)

		return
	}

	codes.forgetApp(username)
	codes.remember(username, true, now.Add(codeRemembered))
	codes.right(username)

	if s, err := ctx.GetSession(); err == nil && strings.EqualFold(s.Username, username) {
		s.SetTwoFactorTOTP(now)

		if err = ctx.SaveSession(s); err != nil {
			ctx.Logger.WithError(err).Warn("The session that turned two-factor sign-in on is asked for a code too")
		}
	}

	ctx.Logger.Infof("Two-factor sign-in turned on for user '%s'", username)
	ctx.ReplyOK()
}

// TwoFactorOffPOST turns two-factor sign-in off for somebody. The hub has asked who wants it: they themselves, with their
// password typed again or a recovery code, or the hub's owner.
func TwoFactorOffPOST(ctx *middlewares.AutheliaCtx) {
	body, ok := twoFactorBody(ctx)
	if !ok {
		return
	}

	// Also for somebody who is gone from the directory: their name is the storage's own.
	username := body.Username
	if details, err := ctx.Providers.UserProvider.GetDetails(body.Username); err == nil && details != nil {
		username = details.Username
	}

	if err := ctx.Providers.StorageProvider.DeleteTOTPConfiguration(ctx, username); err != nil {
		twoFactorFailed(ctx, err)

		return
	}

	codes.forgetApp(username)
	codes.remember(username, false, ctx.GetClock().Now().Add(codeRemembered))
	codes.right(username)

	ctx.Logger.Infof("Two-factor sign-in turned off for user '%s'", username)
	ctx.ReplyOK()
}
