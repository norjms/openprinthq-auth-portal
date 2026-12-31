// SPDX-FileCopyrightText: 2026 James Norman
//
// SPDX-License-Identifier: Apache-2.0

import { FormEvent, useCallback, useEffect, useRef, useState } from "react";

import { useTranslation } from "react-i18next";

import { Button } from "@components/UI/Button";
import { FloatingInput } from "@components/UI/FloatingInput";
import { RedirectionURL } from "@constants/SearchParams";
import { useFlow } from "@hooks/Flow";
import { useUserCode } from "@hooks/OpenIDConnect";
import { useQueryParam } from "@hooks/QueryParam";
import LoginLayout from "@layouts/LoginLayout";
import { UserInfo } from "@models/UserInfo";
import { completeTOTPSignIn } from "@services/OneTimePassword";
import { signOut } from "@services/SignOut";
import { getBasePath } from "@utils/BasePath";

export interface Props {
    userInfo: UserInfo;
    onLookAgain: () => void;
    onSignedIn: (_redirectURL: string | undefined) => void;
}

const DIGITS = 6;

// The second step for somebody who turned two-factor sign-in on: the code their authenticator app shows. The hub's own
// page sets it up and takes the recovery codes, so there is nothing here to add or remove.
const AhiCode = function (props: Props) {
    const { t: translate } = useTranslation();
    const redirectionURL = useQueryParam(RedirectionURL);
    const { flow, id: flowID, subflow } = useFlow();
    const userCode = useUserCode();
    const [code, setCode] = useState("");
    const [error, setError] = useState("");
    const [busy, setBusy] = useState(false);
    const fieldRef = useRef<HTMLInputElement>(null);
    const { onLookAgain, onSignedIn } = props;

    useEffect(() => {
        fieldRef.current?.focus();
    }, []);

    // Somebody who typed the code in another tab is signed in here too.
    useEffect(() => {
        const back = () => {
            if (document.visibilityState === "visible") onLookAgain();
        };
        document.addEventListener("visibilitychange", back);
        return () => document.removeEventListener("visibilitychange", back);
    }, [onLookAgain]);

    const signIn = useCallback(
        async (digits: string) => {
            setBusy(true);
            setError("");
            try {
                const res = await completeTOTPSignIn(digits, redirectionURL, flowID, flow, subflow, userCode);
                if (res && !res.limited) {
                    onSignedIn(res.data?.redirect);
                    return;
                }
                const minutes = Math.max(1, Math.ceil((res?.retryAfter ?? 60) / 60));
                setError(translate("Too many tries. Wait {{minutes}} min, then type a new code.", { minutes }));
            } catch {
                setError(translate("That code didn't work. Type the one the app shows now."));
            }
            setCode("");
            setBusy(false);
            fieldRef.current?.focus();
        },
        [redirectionURL, flowID, flow, subflow, userCode, onSignedIn, translate],
    );

    const handleChange = (value: string) => {
        const digits = value.replaceAll(/\D/g, "").slice(0, DIGITS);
        setCode(digits);
        if (digits.length === DIGITS && !busy) void signIn(digits);
    };

    const handleSubmit = (event: FormEvent) => {
        event.preventDefault();
        if (busy) return;
        if (code.length === DIGITS) void signIn(code);
        else setError(translate("The code has 6 digits."));
    };

    const handleSomeoneElse = async () => {
        await signOut(undefined).catch(console.error);
        window.location.assign(`${getBasePath()}/${window.location.search}`);
    };

    return (
        <LoginLayout
            id="code-stage"
            title={`${translate("Hi")} ${props.userInfo.display_name}`}
            subtitle={translate("Type the 6 digits your authenticator app shows for OpenPrintHQ.")}
        >
            <form id="form-code" className="ahi-body" onSubmit={handleSubmit}>
                <FloatingInput
                    ref={fieldRef}
                    id="code-textfield"
                    label={translate("Code")}
                    className="ahi-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    value={code}
                    readOnly={busy}
                    error={error !== ""}
                    aria-describedby={error ? "code-error" : undefined}
                    onChange={(event) => handleChange(event.target.value)}
                />
                {error ? (
                    <p id="code-error" className="ahi-error" role="alert">
                        {error}
                    </p>
                ) : null}
                <Button id="code-button" type="submit" variant="default" className="w-full" disabled={busy}>
                    {translate("Sign in")}
                </Button>
                <p className="ahi-help">
                    <a id="lost-phone" href="/account/two-factor/lost">
                        {translate("Lost your phone?")}
                    </a>
                    {" · "}
                    <button id="someone-else" type="button" className="ahi-link" onClick={() => void handleSomeoneElse()}>
                        {translate("Sign in as someone else")}
                    </button>
                </p>
            </form>
        </LoginLayout>
    );
};

export default AhiCode;
