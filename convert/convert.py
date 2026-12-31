#!/usr/bin/env python3
"""Turn an Authelia release into OpenPrintHQ's sign-in: Authelia with its web portal in the OpenPrintHQ look.

    python3 convert/convert.py <Authelia source tree> <openprinthq-ui tree, with its dependencies installed>

The web portal (web/) changes, and two things in the server: when a session ends (step 5) and who is asked for a code
(step 6). Everything else in
Authelia's server, its API and its configuration are as in the release it is built from. The same steps run for
every release:

1. Look. The values come from the pinned openprinthq-ui release (dist/theme.css) and its bundled fonts
   (Manrope, Sora and JetBrains Mono, all under the SIL Open Font License), copied into web/src/ahi/. Every one
   of Authelia's themes is mapped onto them (web/src/ahi/ahi.css).
2. Frame. Authelia's two page layouts are replaced by the OpenPrintHQ frame: the OpenPrintHQ mark and name above
   one glass card, and a footer under it naming the installation and Authelia. The replacement only happens
   while the upstream layouts take exactly the props and use exactly the parts they had when this script was
   written; anything new stops the conversion.
3. Copy. The sign-in form: labels without asterisks, "Keep me signed in" as a toggle, and, with Authelia's own
   password reset off, a line saying who gives a new password link. With a reset address configured
   (authentication_backend.password_reset.custom_url), Authelia's own link to it stays, worded "Forgot your
   password?", and opens the address in the same tab (OpenPrintHQ's hub page, /account/password, links back to
   the sign-in).
   The password again. Before something sensitive the hub asks for the password once more (max_age=1). Authelia
   shows its consent page first, whose Accept leads to the password; here the page asks for the password at once,
   without the list of what OpenPrintHQ may know about a person, and Cancel goes back to the app.
   Several tabs. When someone signs in in one tab, the others that wait here go back to the page they were on
   (hooks/AhiBack.ts); Authelia would tell in each that they are signed in.
4. No access. A page at /denied, where the proxy sends someone signed in whom Authelia refused (403).
5. When a session ends. OpenPrintHQ is one app with one sign-in, and this decides for all of it:
   - session.inactivity, session.expiration and session.remember_me hold wherever the session is read. Authelia
     checks the idle time only in forward auth, so its OpenID Connect sign-in still let in a person whose session
     had been idle too long; and it renews the expiration on use, so a busy session never ended.
   - Only a person counts as activity: a page they open, or a request marked X-OpenPrintHQ-Activity: 1, which
     OpenPrintHQ's pages send when someone moves, types or clicks. Requests a page makes by itself don't.
   - Forward auth's answer says when the person last typed their password and when the session ends
     (Remote-Session-Since, -Idle and -Ends, in Unix time), so an app can ask for the password again before
     something sensitive and can sign its pages out on time.
6. Two-factor sign-in. Authelia asks for a second factor where a rule says so, of everyone. Here each person turns it
   on for their own login, on the hub's page (/account/two-factor), and is then asked for a code wherever a sign-in is
   asked for, whatever the rules say; nobody else sees a difference (openprinthq_twofactor.go). The page that asks for
   the code is OpenPrintHQ's (components/AhiCode.tsx), and Authelia's own pages for adding and removing an app, a
   security key or a passkey no longer do anything.

Every exact edit names text that must appear a set number of times, and every selector the stylesheet reaches
into upstream markup with is checked to still exist (HOOKS). When a release changes any of it, the script stops
and says what is missing, rather than guessing; fix it here and run it again.
"""

from __future__ import annotations

import json
import re
import shutil
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
FILES = HERE / "files"
WEB = "web"
SRC = "web/src"

# Fonts from openprinthq-ui's pinned @fontsource packages: (package, file prefix, weights). Latin and Latin
# Extended are bundled; other scripts fall back to the system font.
FONTS = (("manrope", "manrope", (400, 500, 600, 700)), ("sora", "sora", (500, 600)),
         ("jetbrains-mono", "jetbrains-mono", (400,)))
SUBSETS = ("latin-ext", "latin")

# Upstream files replaced whole, with what they must still look like for the replacement to be right: their
# Props interface, exactly, and the set of modules they import.
REPLACED = {
    "layouts/LoginLayout.tsx": (
        "export interface Props {\n"
        "    id?: string;\n"
        "    children?: ReactNode;\n"
        "    title?: null | string;\n"
        "    titleTooltip?: null | string;\n"
        "    subtitle?: null | string;\n"
        "    subtitleTooltip?: null | string;\n"
        "    userInfo?: UserInfo;\n"
        "    maxWidth?: false | string;\n"
        "}",
        {"react", "react-i18next", "@assets/images/user.svg?react", "@components/AppBarLoginPortal",
         "@components/Brand", "@components/PrivacyPolicyDrawer", "@components/TypographyWithTooltip",
         "@constants/constants", "@contexts/LanguageContext", "@models/LocaleInformation", "@models/UserInfo",
         "@services/LocaleInformation", "@utils/Configuration", "@utils/Styles"},
    ),
    "layouts/MinimalLayout.tsx": (
        "export interface Props {\n"
        "    id?: string;\n"
        "    children?: ReactNode;\n"
        "    title?: null | string;\n"
        "    userInfo?: UserInfo;\n"
        "}",
        {"react", "react-i18next", "@assets/images/user.svg?react", "@components/AppBarLoginPortal",
         "@components/PrivacyPolicyDrawer", "@components/TypographyWithTooltip", "@constants/constants",
         "@models/UserInfo", "@utils/Configuration"},
    ),
}

# Files added; none may exist upstream.
ADDED = ("ahi/ahi.css", "components/AhiCode.tsx", "components/AhiFrame.tsx", "components/AhiFooter.tsx", "components/AhiMark.tsx",
         "components/AhiTwoFactor.tsx",
         "hooks/AhiBack.ts", "hooks/AhiInstall.ts",
         "views/Denied/DeniedView.tsx")

# Files added to the server (steps 5 and 6); none may exist upstream.
SERVER = ("internal/session/openprinthq.go", "internal/session/openprinthq_test.go",
          "internal/handlers/openprinthq.go", "internal/handlers/openprinthq_computer.go",
          "internal/handlers/openprinthq_computer_test.go", "internal/handlers/openprinthq_twofactor.go",
          "internal/handlers/openprinthq_twofactor_test.go")

# Upstream markup the stylesheet and the added files rely on. Each must still be there.
HOOKS = {
    "components/UI/FloatingInput.tsx": ['data-slot="floating-input"', "<label"],
    "components/UI/Switch.tsx": ['data-slot="switch"', 'data-slot="switch-thumb"', "data-size={size}"],
    "components/UI/Button.tsx": ['"data-slot": "button"', 'ghost: "text-secondary hover:bg-secondary/10"'],
    "components/UI/PasswordVisibilityToggle.tsx": ["absolute right-2 top-1/2 -translate-y-1/2"],
    "components/UI/DropdownMenu.tsx": ['data-slot="dropdown-menu-content"'],
    "components/UI/Dialog.tsx": ['data-slot="dialog-content"'],
    "components/UI/Sheet.tsx": ['data-slot="sheet-content"'],
    "components/AppBarLoginPortal.tsx": ["<header"],
    "layouts/SettingsLayout.tsx": ['className="fixed top-0 z-50 w-full bg-primary text-primary-foreground"'],
    "components/PrivacyPolicyDrawer.tsx": ["const PrivacyPolicyDrawer"],
    "components/PrivacyPolicyLink.tsx": ['ComponentProps<"a">'],
    "constants/constants.ts": ["export const EncodedName", "export const EncodedURL"],
    "utils/BasePath.ts": ["export function getBasePath()"],
    "utils/Configuration.ts": ["export function getPrivacyPolicyEnabled()"],
    "hooks/Flow.ts": ["export function useFlow()"],
    "hooks/OpenIDConnect.ts": ["export function useUserCode()"],
    "services/OneTimePassword.ts": ["export function completeTOTPSignIn("],
    "services/SignOut.ts": ["export async function signOut("],
    "hooks/QueryParam.ts": ["export function useQueryParam(queryParam: string)"],
    "services/LocaleInformation.ts": ["export async function getLocaleInformation()"],
    "contexts/LanguageContext.tsx": ["export function useLanguageContext()"],
    "views/LoginPortal/SecondFactor/SecondFactorForm.tsx": ['id={"second-factor-stage"}',
                                                            "my-4 min-w-[300px] rounded-[10px] border border-border p-8"],
    "views/LoginPortal/SecondFactor/MethodContainer.tsx": ["text-[#5858ff]"],
    "views/LoginPortal/AuthenticatedView/AuthenticatedView.tsx": ["rounded-[10px] border border-border p-8"],
    "views/LoginPortal/FirstFactor/FirstFactorForm.tsx": ['id="sign-in-button"', 'id="reset-password-button"',
                                                          'id="remember-checkbox"'],
}

# The portal's English words that change, by file and key: the sign-in form's wording, and sentence case where
# Authelia uses title case. Authelia's other languages keep their own words. ("Push Notification" stays: the
# portal compares that title by its English words.)
WORDS = {
    "portal": {
        "Remember me": "Keep me signed in",
        "Reset password?": "Forgot your password?",
        "Logout": "Sign out",
        "Switch User": "Switch user",
        "Account Settings": "Account settings",
        "One-Time Password": "One-time password",
        "Enter One-Time Password": "Enter your one-time password",
        "Security Key": "Security key",
        "Security Key - WebAuthn": "Security key (WebAuthn)",
        "Privacy Policy": "Privacy policy",
    },
    "settings": {
        "User Settings": "User settings",
    },
    "consent": {
        "Consent Request": "Consent request",
        "Requested Permissions": "Requested permissions",
        "Requested Resources": "Requested resources",
        "Information Shared": "Information shared",
        "Remember Consent": "Remember consent",
        "Token Audience": "Token audience",
        "Debug Information": "Debug information",
        "Error Code": "Error code",
    },
}
# Words the added parts use, in English; other languages fall back to these.
NEW_WORDS = (
    "Is it still you?",
    "Use your OpenPrintHQ sign-in.",
    "Forgot your password? Ask the hub's owner for a new link.",
    "Signing in to {{name}}.",
    "Protected by",
    "You do not have access",
    "Your sign-in works, but it is not allowed to open {{app}}. Ask the hub's owner to give you access.",
    "this page",
    "Back to the hub",
    "Type the 6 digits your authenticator app shows for OpenPrintHQ.",
    "Code",
    "Lost your phone?",
    "Sign in as someone else",
    "The code has 6 digits.",
    "That code didn't work. Type the one the app shows now.",
    "Too many tries. Wait {{minutes}} min, then type a new code.",
)


class ConvertError(SystemExit):
    pass


def fail(message: str) -> None:
    raise ConvertError(f"convert: {message}")


def read(root: Path, rel: str) -> str:
    path = root / rel
    if not path.is_file():
        fail(f"{rel}: missing")
    return path.read_text(encoding="utf-8")


def edit(root: Path, rel: str, old: str, new: str, count: int = 1) -> None:
    text = read(root, rel)
    found = text.count(old)
    if found != count:
        fail(f"{rel}: expected {count} of {old[:80]!r}, found {found}")
    (root / rel).write_text(text.replace(old, new), encoding="utf-8")


def sub(root: Path, rel: str, pattern: str, new, count: int = 1) -> None:
    text = read(root, rel)
    out, n = re.subn(pattern, new, text, flags=re.S)
    if n != count:
        fail(f"{rel}: expected {count} match of /{pattern[:80]}/, found {n}")
    (root / rel).write_text(out, encoding="utf-8")


def imports(text: str) -> set[str]:
    return set(re.findall(r'^import\s[^;]*?from\s+"([^"]+)";', text, flags=re.M | re.S))


def check_hooks(root: Path) -> None:
    for rel, needles in HOOKS.items():
        text = read(root, f"{SRC}/{rel}")
        for needle in needles:
            if needle not in text:
                fail(f"{SRC}/{rel}: no longer has {needle!r}, which the OpenPrintHQ look relies on")


def replace_layouts(root: Path) -> None:
    for rel, (props, modules) in REPLACED.items():
        text = read(root, f"{SRC}/{rel}")
        if props not in text:
            fail(f"{SRC}/{rel}: its Props changed upstream; update convert/files/{SRC}/{rel} to match")
        found = imports(text)
        if found != modules:
            fail(f"{SRC}/{rel}: its imports changed upstream (added {sorted(found - modules)}, "
                 f"removed {sorted(modules - found)}); review what the layout now does")
        ours = (FILES / SRC / rel).read_text(encoding="utf-8")
        if props not in ours:
            fail(f"convert/files/{SRC}/{rel}: its Props differ from the upstream ones")
        (root / SRC / rel).write_text(ours, encoding="utf-8")


def add_files(root: Path) -> None:
    for rel in ADDED:
        target = root / SRC / rel
        if target.exists():
            fail(f"{SRC}/{rel}: exists upstream; this release has a file of the same name")
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy(FILES / SRC / rel, target)


def look(root: Path, ui: Path) -> None:
    theme = ui / "dist/theme.css"
    if not theme.is_file():
        fail(f"{theme}: missing; is this an openprinthq-ui tree?")
    out = root / SRC / "ahi"
    shutil.copy(theme, out / "theme.css")
    fonts = out / "fonts"
    fonts.mkdir(exist_ok=True)
    faces = ["/* Written by convert/convert.py from openprinthq-ui's @fontsource packages (SIL Open Font License). */"]
    for package, prefix, weights in FONTS:
        base = ui / "node_modules/@fontsource" / package
        if not (base / "LICENSE").is_file():
            fail(f"{base}: missing; install openprinthq-ui's dependencies first")
        shutil.copy(base / "LICENSE", fonts / f"{prefix}-LICENSE.txt")
        for weight in weights:
            for subset in SUBSETS:
                css = read(base, f"{subset}-{weight}.css")
                woff2 = f"{prefix}-{subset}-{weight}-normal.woff2"
                if f"./files/{woff2}" not in css:
                    fail(f"{base}/{subset}-{weight}.css: no {woff2}")
                shutil.copy(base / "files" / woff2, fonts / woff2)
                # Only the woff2 source; every browser the portal supports reads it.
                css = re.sub(r"src: url\(\./files/([^)]+\.woff2)\) format\('woff2'\)(, url\([^)]+\) format\('woff'\))?;",
                             r"src: url(./fonts/\1) format('woff2');", css)
                if "./files/" in css:
                    fail(f"{base}/{subset}-{weight}.css: a font source this script does not understand")
                faces.append(css.strip())
    (out / "fonts.css").write_text("\n\n".join(faces) + "\n", encoding="utf-8")
    edit(root, f"{SRC}/index.css", '@import "@themes/tailwind-themes.css";',
         '@import "@themes/tailwind-themes.css";\n@import "./ahi/ahi.css";')
    sub(root, f"{SRC}/index.css", r'font-family:\s*"Roboto",\s*"Helvetica",\s*"Arial",\s*sans-serif;',
        "font-family: var(--ah-font-sans);")
    edit(root, f"{WEB}/index.html", '<meta name="theme-color" content="#000000" />',
         '<meta name="theme-color" content="#172028" />\n        <meta name="application-name" content="OpenPrintHQ sign-in" />')
    edit(root, f"{WEB}/index.html", "<title></title>", "<title>OpenPrintHQ</title>")
    # The show-password button sits on the field, which is now under its label rather than around it.
    edit(root, f"{SRC}/components/UI/PasswordVisibilityToggle.tsx", "absolute right-2 top-1/2 -translate-y-1/2 p-1",
         "absolute right-2 bottom-0 flex h-[38px] items-center p-1")


def sign_in_form(root: Path) -> None:
    rel = f"{SRC}/views/LoginPortal/FirstFactor/FirstFactorForm.tsx"
    edit(root, rel, '<LoginLayout id="first-factor-stage" title={translate("Sign in")}>',
         '<LoginLayout\n            id="first-factor-stage"\n            title={translate("Sign in")}\n'
         '            subtitle={translate("Use your OpenPrintHQ sign-in.")}\n        >')
    edit(root, rel, 'label={`${translate("Username")} *`}', 'label={translate("Username")}')
    edit(root, rel, 'label={`${translate("Password")} *`}', 'label={translate("Password")}')
    edit(root, rel, 'import { Checkbox } from "@components/UI/Checkbox";', 'import { Switch } from "@components/UI/Switch";')
    sub(root, rel, r'<Checkbox(\s+id="remember-checkbox")', r"<Switch\1")
    # Authelia's own reset is off in an OpenPrintHQ installation unless a reset address is set: say who helps.
    help_line = ('(\n<p id="ahi-password-help" className="ahi-help">\n'
                 '{translate("Forgot your password? Ask the hub\'s owner for a new link.")}\n</p>\n)')
    sub(root, rel, r'(\{translate\("Reset password\?"\)\}\s*</button>\s*</div>\s*\) : )null(\})',
        lambda m: m.group(1) + help_line + m.group(2))
    sub(root, rel, r'(<div className=")-my-2 flex w-full flex-row justify-end(">\s*<button\s+id="reset-password-button")',
        r"\1flex w-full flex-row justify-center\2")
    # The reset address is the hub's own page, which links back here: open it in this tab, not a new one.
    edit(root, rel, "window.open(props.resetPasswordCustomURL);",
         "window.location.assign(props.resetPasswordCustomURL);")
    edit(root, rel, 'className="cursor-pointer py-[13.5px] text-base text-primary underline-offset-4 hover:underline"',
         'className="cursor-pointer text-xs text-primary underline-offset-4 hover:underline"')


def password_again(root: Path) -> None:
    rel = f"{SRC}/views/ConsentPortal/OpenIDConnect/DecisionFormView.tsx"
    edit(root, rel, "                    setResponse(r);\n                    setClaims(r.claims || []);\n",
         "                    setResponse(r);\n                    setClaims(r.claims || []);\n"
         '                    if (r.require_login) setStep("authenticate");\n')
    # Cancel goes back to where the person was: Authelia takes no answer for the app before the password.
    edit(root, rel, "                    handleCancel();\n",
         "                    {\n                        const back = pageBefore(state.default_redirection_url);\n"
         "                        if (back) redirect(back);\n                        else await handleReject();\n"
         "                    }\n")
    edit(root, rel, 'import { useFlow } from "@hooks/Flow";\n',
         'import { pageBefore } from "@hooks/AhiBack";\nimport { useFlow } from "@hooks/Flow";\n')
    sub(root, rel, r"    const handleCancel = useCallback\(\(\) => \{.*?\n    \}, \[\]\);\n\n", "")
    edit(root, rel, 'tooltip={translate("Return to the consent request")}', 'tooltip={translate("Cancel", { ns: "portal" })}')
    edit(root, rel, 'subtitle={translate("Consent Request")}',
         'subtitle={authenticating ? translate("Is it still you?", { ns: "portal" }) : translate("Consent Request")}')
    sub(root, rel, r"(                <div className=\"flex w-full items-center justify-center\">\s*<LogoutButton />.*?<SwitchUserButton />"
                   r"\s*</div>\n)", r"                {authenticating ? null : (\n\1                )}\n")
    sub(root, rel, r"(                    <DecisionFormRequest\n.*?/>\n)",
        r"                    {authenticating ? null : (\n\1                    )}\n")
    edit(root, rel, '{translate("Submit", { ns: "settings" })}', '{translate("Sign in", { ns: "portal" })}')


def back_to_the_page(root: Path) -> None:
    rel = f"{SRC}/views/LoginPortal/LoginPortal.tsx"
    edit(root, rel, 'import { useConfiguration } from "@hooks/Configuration";\n',
         'import { wayBack } from "@hooks/AhiBack";\nimport { useConfiguration } from "@hooks/Configuration";\n')
    edit(root, rel, "            if (configuration.available_methods.size === 0) {\n"
         "                navigate(AuthenticatedRoute, false);\n",
         "            const back = configuration.available_methods.size === 0 ? wayBack(state!.default_redirection_url) : null;\n"
         "            if (back) {\n                redirector(back);\n"
         "            } else if (configuration.available_methods.size === 0) {\n"
         "                navigate(AuthenticatedRoute, false);\n")
    edit(root, rel, "    }, [state, userInfo, configuration, navigate, localStorageMethod]);",
         "    }, [state, userInfo, configuration, navigate, localStorageMethod, redirector]);")


def denied_page(root: Path) -> None:
    rel = f"{SRC}/App.tsx"
    edit(root, rel, 'const RevokeResetPasswordTokenView = lazy(() => import("@views/Revoke/RevokeResetPasswordTokenView"));',
         'const RevokeResetPasswordTokenView = lazy(() => import("@views/Revoke/RevokeResetPasswordTokenView"));\n'
         'const DeniedView = lazy(() => import("@views/Denied/DeniedView"));')
    edit(root, rel, "<Route path={LogoutRoute} element={<SignOut />} />",
         '<Route path={LogoutRoute} element={<SignOut />} />\n<Route path="/denied" element={<DeniedView />} />')


def one_session(root: Path) -> None:
    for rel in SERVER:
        target = root / rel
        if target.exists():
            fail(f"{rel}: exists upstream; this release has a file of the same name")
        shutil.copy(FILES / rel, target)
    # A session that is over is nobody's, wherever it is read.
    edit(root, "internal/session/session.go",
         "\tif err = json.Unmarshal(userSessionJSON, &userSession); err != nil {\n"
         "\t\treturn p.NewDefaultUserSession(), err\n\t}\n\n\treturn userSession, nil\n}\n",
         "\tif err = json.Unmarshal(userSessionJSON, &userSession); err != nil {\n"
         "\t\treturn p.NewDefaultUserSession(), err\n\t}\n\n"
         "\tif userSession.Ended(p.Config, time.Now()) {\n"
         "\t\treturn p.NewDefaultUserSession(), p.sessionHolder.Destroy(ctx)\n\t}\n\n"
         "\treturn userSession, nil\n}\n")
    rel = "internal/handlers/handler_authz_authn.go"
    edit(root, rel, "\tif !userSession.KeepMeLoggedIn {\n\t\tmodified = true\n",
         "\tif !userSession.KeepMeLoggedIn && !isAnonymous && isUserActivity(ctx) {\n\t\tmodified = true\n")
    edit(root, rel, "\t\tLevel: userSession.AuthenticationLevel(ctx.GetConfiguration().WebAuthn.EnablePasskey2FA),\n"
         "\t\tType:  AuthnTypeCookie,\n\t}, nil\n",
         "\t\tLevel:   userSession.AuthenticationLevel(ctx.GetConfiguration().WebAuthn.EnablePasskey2FA),\n"
         "\t\tType:    AuthnTypeCookie,\n"
         "\t\tSession: newSessionTimes(&userSession, manager.GetSessionConfig()),\n\t}, nil\n")
    edit(root, "internal/handlers/handler_authz_types.go", "\tHeader HeaderAuthorization\n}\n",
         "\tHeader HeaderAuthorization\n\n\tSession *SessionTimes\n}\n")
    edit(root, "internal/handlers/handler_authz_common.go",
         "\t\tctx.SetResponseHeaderValue(headerRemoteName, authn.Details.DisplayName)\n",
         "\t\tctx.SetResponseHeaderValue(headerRemoteName, authn.Details.DisplayName)\n"
         "\t\tsetSessionTimes(ctx, authn.Session)\n")
    # A connected computer: a session for the hub, for the person its key stands for (openprinthq_computer.go).
    edit(root, "internal/session/types.go", "\tElevations Elevations\n}\n\n// TOTP holds",
         "\tElevations Elevations\n\n"
         "\t// ComputerSince is when a connected computer got this session, 0 for one that somebody signed in for.\n"
         "\tComputerSince int64 `json:\",omitempty\"`\n}\n\n// TOTP holds")
    edit(root, "internal/server/handlers.go", "\tr.POST(\"/api/logout\", middlewareAPI(handlers.LogoutPOST))\n",
         "\tr.POST(\"/api/logout\", middlewareAPI(handlers.LogoutPOST))\n"
         "\tr.POST(\"/api/openprinthq/computer/session\", middlewareAPI(handlers.ComputerSessionPOST))\n")


def two_factor(root: Path) -> None:
    handlers = "internal/handlers"
    # Forward auth, for every page and request.
    edit(root, f"{handlers}/handler_authz.go", "\t\tobject,\n\t)\n\n\tif err != nil {\n\t\tauthn.Object = object\n",
         "\t\tobject,\n\t)\n\n\trequired = levelFor(ctx, authn.Details.Username, required)\n\n"
         "\tif err != nil {\n\t\tauthn.Object = object\n")
    # OpenID Connect: the hub, the store and the model library.
    subject = "authorization.Subject{Username: userSession.Username, Groups: userSession.Groups, IP: ctx.RemoteIP()}"
    core = f"{handlers}/handler_oauth2_authorization_consent_core.go"
    edit(root, core, f"level := policy.GetRequiredLevel({subject})",
         f"level := levelFor(ctx, userSession.Username, policy.GetRequiredLevel({subject}))")
    for name, count in (("level := ", 1), ("required := ", 1)):
        edit(root, f"{handlers}/response.go", f"{name}client.GetAuthorizationPolicyRequiredLevel({subject})",
             f"{name}levelFor(ctx, userSession.Username, client.GetAuthorizationPolicyRequiredLevel({subject}))", count)
    edit(root, core, f"client.IsAuthenticationLevelSufficient(userSession.AuthenticationLevel(ctx.Configuration.WebAuthn.EnablePasskey2FA), {subject})",
         "authorization.IsAuthLevelSufficient(userSession.AuthenticationLevel(ctx.Configuration.WebAuthn.EnablePasskey2FA), "
         f"levelFor(ctx, userSession.Username, client.GetAuthorizationPolicyRequiredLevel({subject})))")
    for rel, count in (("handler_oauth2_consent.go", 4), ("handler_oauth2_device_authorization.go", 1)):
        edit(root, f"{handlers}/{rel}", f"client.IsAuthenticationLevelSufficient(level, {subject})",
             f"authorization.IsAuthLevelSufficient(level, levelFor(ctx, userSession.Username, "
             f"client.GetAuthorizationPolicyRequiredLevel({subject})))", count)
    # After the password: the code is next, and nowhere to go yet.
    edit(root, f"{handlers}/response.go", "func Handle1FAResponse(ctx *middlewares.AutheliaCtx, targetURI, requestMethod, username string, groups []string) {\n\tvar err error\n\n",
         "func Handle1FAResponse(ctx *middlewares.AutheliaCtx, targetURI, requestMethod, username string, groups []string) {\n\tvar err error\n\n"
         "\tif asksForCode(ctx, username) {\n\t\tctx.ReplyOK()\n\n\t\treturn\n\t}\n\n")
    edit(root, f"{handlers}/response.go",
         "level == authentication.OneFactor && !ctx.Providers.Authorizer.IsSecondFactorEnabled():",
         "level == authentication.OneFactor && !ctx.Providers.Authorizer.IsSecondFactorEnabled() && "
         "!asksForCode(ctx, userSession.Username):")
    edit(root, f"{handlers}/handler_configuration.go",
         "\t\tbody.AvailableMethods = ctx.AvailableSecondFactorMethods()\n\t}\n",
         "\t\tbody.AvailableMethods = ctx.AvailableSecondFactorMethods()\n"
         "\t} else if s, err := ctx.GetSession(); err == nil && asksForCode(ctx, s.Username) {\n"
         "\t\tbody.AvailableMethods = append(body.AvailableMethods, model.SecondFactorMethodTOTP)\n\t}\n")
    edit(root, f"{handlers}/handler_configuration.go", '\t"github.com/authelia/authelia/v4/internal/middlewares"\n',
         '\t"github.com/authelia/authelia/v4/internal/middlewares"\n\t"github.com/authelia/authelia/v4/internal/model"\n')
    # Wrong codes: Authelia limits an address, not how often one person's codes are guessed.
    edit(root, f"{handlers}/handler_sign_totp.go",
         "\tif valid, step, err = ctx.Providers.TOTP.Validate(ctx, bodyJSON.Token, config); err != nil {\n",
         "\tif tooManyCodes(ctx, userSession.Username) {\n\t\treturn\n\t}\n\n"
         "\tif valid, step, err = ctx.Providers.TOTP.Validate(ctx, bodyJSON.Token, config); err != nil {\n")
    edit(root, f"{handlers}/handler_sign_totp.go",
         "\tdoMarkAuthenticationAttempt(ctx, true, regulation.NewBan(regulation.BanTypeNone, userSession.Username, nil), regulation.AuthTypeTOTP, nil)\n",
         "\tcodes.right(userSession.Username)\n\tdoMarkAuthenticationAttempt(ctx, true, regulation.NewBan(regulation.BanTypeNone, userSession.Username, nil), regulation.AuthTypeTOTP, nil)\n")
    # The hub's page sets it up, so the hub asks here, and nobody adds or removes a second factor any other way.
    server = "internal/server/handlers.go"
    sub(root, server, r'\t\tr\.DELETE\("/api/secondfactor/totp", middlewareElevated1FA[^\n]*\n\n'
                      r'(?:\t\tr\.[A-Z]+\("/api/secondfactor/totp/register", middlewareElevated1FA[^\n]*\n){4}', "")
    sub(root, server, r'\n(?:\t\tr\.[A-Z]+\("/api/secondfactor/webauthn/credential/register", middlewareElevated1FA[^\n]*\n){3}\n'
                      r'(?:\t\tr\.[A-Z]+\("/api/secondfactor/webauthn/credential/\{credentialID\}", middlewareElevated1FA[^\n]*\n){2}', "")
    edit(root, server, '\tr.POST("/api/openprinthq/computer/session", middlewareAPI(handlers.ComputerSessionPOST))\n',
         '\tr.POST("/api/openprinthq/computer/session", middlewareAPI(handlers.ComputerSessionPOST))\n'
         '\tr.POST("/api/openprinthq/two-factor/people", middlewareAPI(handlers.TwoFactorPeoplePOST))\n'
         '\tr.POST("/api/openprinthq/two-factor/start", middlewareAPI(handlers.TwoFactorStartPOST))\n'
         '\tr.POST("/api/openprinthq/two-factor/confirm", middlewareAPI(handlers.TwoFactorConfirmPOST))\n'
         '\tr.POST("/api/openprinthq/two-factor/off", middlewareAPI(handlers.TwoFactorOffPOST))\n')
    edit(root, f"{SRC}/views/Settings/SettingsRouter.tsx",
         'import TwoFactorAuthenticationView from "@views/Settings/TwoFactorAuthentication/TwoFactorAuthenticationView";\n', "")
    routes = 'import { IndexRoute, SecuritySubRoute, SettingsTwoFactorAuthenticationSubRoute } from "@constants/Routes";\n'
    edit(root, f"{SRC}/views/Settings/SettingsRouter.tsx", routes,
         'import TwoFactorAuthenticationView from "@components/AhiTwoFactor";\n' + routes)
    # The page that asks for the code.
    rel = f"{SRC}/views/LoginPortal/LoginPortal.tsx"
    edit(root, rel, 'const SecondFactorForm = lazy(() => import("@views/LoginPortal/SecondFactor/SecondFactorForm"));\n',
         'const SecondFactorForm = lazy(() => import("@views/LoginPortal/SecondFactor/SecondFactorForm"));\n'
         'const AhiCode = lazy(() => import("@components/AhiCode"));\n')
    edit(root, rel, "                    state && userInfo && configuration ? (\n                        <SecondFactorForm\n",
         "                    userInfo?.has_totp ? (\n                        <AhiCode userInfo={userInfo} onLookAgain={fetchState} "
         "onSignedIn={handleAuthSuccess} />\n                    ) : state && userInfo && configuration ? (\n"
         "                        <SecondFactorForm\n")
    # With both factors done there is nothing left to type: back to the page, as after the password without a code.
    edit(root, rel, "            const back = configuration.available_methods.size === 0 ? wayBack(state!.default_redirection_url) : null;\n",
         "            const done =\n                configuration.available_methods.size === 0 ||\n"
         "                state!.authentication_level === AuthenticationLevel.TwoFactor;\n"
         "            const back = done ? wayBack(state!.default_redirection_url) : null;\n")
    edit(root, rel, "            } else if (configuration.available_methods.size === 0) {\n", "            } else if (done) {\n")


def words(root: Path) -> None:
    for namespace, changes in WORDS.items():
        rel = f"internal/server/locales/en/{namespace}.json"
        data = json.loads(read(root, rel))
        for key, value in changes.items():
            if key not in data:
                fail(f"{rel}: no {key!r}")
            data[key] = value
        if namespace == "portal":
            for key in NEW_WORDS:
                if key in data:
                    fail(f"{rel}: already has {key!r}")
                data[key] = key
        (root / rel).write_text(json.dumps(data, ensure_ascii=False, indent="\t") + "\n", encoding="utf-8")


def check_copy(root: Path) -> None:
    """No em dashes in anything this script adds or writes."""
    paths = [root / SRC / rel for rel in ADDED] + [root / SRC / rel for rel in REPLACED]
    paths += [root / f"internal/server/locales/en/{namespace}.json" for namespace in WORDS]
    for path in paths:
        if "\u2014" in path.read_text(encoding="utf-8"):
            fail(f"{path.relative_to(root)}: an em dash")


def convert(root: Path, ui: Path) -> None:
    if not (root / SRC / "App.tsx").is_file():
        fail(f"{root}: not an Authelia source tree")
    check_hooks(root)
    replace_layouts(root)
    add_files(root)
    look(root, ui)
    sign_in_form(root)
    password_again(root)
    back_to_the_page(root)
    denied_page(root)
    one_session(root)
    two_factor(root)
    words(root)
    check_copy(root)


def main(argv: list[str]) -> None:
    if len(argv) != 3:
        raise SystemExit("usage: convert.py <authelia source> <openprinthq-ui tree>")
    convert(Path(argv[1]), Path(argv[2]))
    print("convert: done")


if __name__ == "__main__":
    main(sys.argv)
