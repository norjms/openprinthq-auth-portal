# openprinthq-auth-portal

OpenPrintHQ's sign-in: [Authelia](https://github.com/authelia/authelia) with its web portal converted to the
OpenPrintHQ look. An OpenPrintHQ installation serves it at `/authelia` of the hub's name. Sign in, second factor,
consent, signed in, sign out and settings all keep Authelia's behaviour; only how they look and a few English words
change, and a "no access" page is added for people who are signed in but may not open something. One thing in the
server changes too: [when a session ends](#when-a-session-ends).

This repository holds no copy of Authelia. It holds the steps that turn an Authelia **release** into this image,
and the build applies them to the release named in `upstream.env`:

| File | What it is |
|---|---|
| `upstream.env` | The Authelia release built (its tag, the commit the tag must point at, and its official image), and the [openprinthq-ui](https://github.com/norjms/openprinthq/tree/main/ui) release (`ui-vX.Y.Z` tags of norjms/openprinthq) that supplies the colours, sizes and fonts. |
| `convert/convert.py` | The conversion, as a script. Each edit names the exact text it changes, and every part of Authelia's markup the look relies on is checked; the build stops, naming what is missing, if a release no longer has it. |
| `convert/files/` | Files added to the portal: the stylesheet, the OpenPrintHQ frame (mark, card, footer), and the "no access" page. |
| `Dockerfile` | Fetches both releases, checks their commits, runs the conversion, builds the portal and Authelia's binary from the same source, and puts the binary into the official image of that release. |
| `tests/` | The conversion's tests, a check of what this repository may contain, and `screens.sh`, which renders every page of a built image at 1920 x 1080 and 1280 x 860 and checks it. |
| `.github/workflows/checks.yml` | On every pull request and push to `main`: the repository check, the pinned releases fetched, and the conversion tests. Images are not built here. |
| `.github/workflows/upstream-watch.yml` | Checks daily for a new Authelia release and opens a pull request moving `upstream.env` to it, saying whether the conversion still applies. |

## Keeping up with Authelia

1. A new release appears; the watch opens a pull request `Authelia vX.Y.Z`.
2. If it says the conversion failed, fix the named step in `convert/convert.py` on that branch.
3. Build the image for amd64 and arm64 (`build/release.sh auth-portal <branch>` in openprinthq-deploy), run
   `tests/screens.sh <image> <folder>` and look at the pages, then merge. OpenPrintHQ's installer then pins the new
   image by digest.

The image is `ghcr.io/norjms/openprinthq-auth-portal`, tagged `sha-<commit>`, the Authelia version without its `v`
and `latest`. The installer pins `openprinthq-auth-portal:4.39.28` (Authelia v4.39.28), the version
hub.artisanprints.us runs.

Only published releases are taken; pre-releases, drafts, branches and nightly builds never are.

## Running it

It is configured exactly like Authelia. Two optional extras:

| Setting | Effect |
|---|---|
| `server.asset_path` with `locales/en/install.json` holding `{"name": "..."}` | The footer says "Signing in to *name*". Without it, the footer names the address people are on. |
| `authentication_backend.password_reset.custom_url` (with `disable: false`) | "Forgot your password?" opens that address in the same tab, for example the hub's own reset page, `https://<hub>/account/password`. Authelia registers none of its own reset endpoints when a custom address is set. Without it (and with `password_reset.disable: true`) the page says to ask the hub's owner for a new link. |

The proxy sends someone Authelia refuses (403) to `/denied?app=<name>` under Authelia's path, for example with
Caddy's `forward_auth`:

```
@denied status 403
handle_response @denied {
	redir * /authelia/denied?app=OpenPrintHQ%20Farm 302
}
```

## When a session ends

OpenPrintHQ is one app with one sign-in, and this decides for all of it, so six things differ from Authelia
(`one_session` in `convert/convert.py`, the Go files in `convert/files/internal/`):

- `session.inactivity`, `session.expiration` and `session.remember_me` hold wherever the session is read: forward
  auth, OpenID Connect and the portal. In Authelia only forward auth looks at the idle time, and a session in use
  renews its expiration without end. Here `expiration` counts from when the password was typed.
- Only a person counts as activity: a page they open, or a request with `X-OpenPrintHQ-Activity: 1`, which
  OpenPrintHQ's pages send when someone moves, types or clicks. What a page asks for by itself does not.
- Before something sensitive the hub asks for the password once more (`max_age=1`). Authelia first shows its consent
  page; here the password is asked for at once, without the list of what the app may know, and Cancel goes back to the
  page before (`password_again`). Every client is OpenPrintHQ's own.
- When someone signs in in one of several tabs, the others that wait on the sign-in page go back to the page they were
  on, or to the hub, instead of saying "Authenticated" (`back_to_the_page`), as long as this is served under the hub's
  own name.
- A computer with OpenPrintHQ for the desktop stays signed in until somebody disconnects it
  (`openprinthq_computer.go`). With the session of a person who typed their password in the last 10 minutes, the hub gets
  a grant (`POST /api/openprinthq/computer`), and later trades it for new sessions (`POST
  /api/openprinthq/computer/session`). A grant is signed with a key made from `session.secret`, names one person, and opens
  nothing for somebody who is gone. Its sessions are kept ones that count their time from their own start, while
  `Remote-Session-Since` stays when the password was typed. Both answer only requests from the installation's own
  network: whatever came through a proxy (`X-Forwarded-For`) or from a page (`Origin`) is refused.
- Forward auth's answer carries `Remote-Session-Since` (when the password was typed), `Remote-Session-Idle` (when it
  ends if nobody does anything more, 0 for never) and `Remote-Session-Ends`, in Unix time.

## Checks

```sh
tests/prepare.sh                              # fetch the pinned releases into work/
python3 -m unittest discover -s tests -v      # the conversion and its failure cases
python3 tests/check_tree.py HEAD              # what the repository may contain, how its commits are made
tests/screens.sh <image> <folder>             # every page, both sizes: no scroll, fonts, contrast
RESET_URL=https://hub.ahi.test/account/password tests/screens.sh <image> <folder>   # the same, with a reset address
```

## Licence

Authelia is licensed under the Apache License, Version 2.0, and so is this repository: see `LICENSE` and
`NOTICE`, which says what was changed. The fonts come from openprinthq-ui's releases under the SIL Open Font
License.
