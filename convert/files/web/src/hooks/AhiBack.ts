// SPDX-FileCopyrightText: 2026 James Norman
//
// SPDX-License-Identifier: Apache-2.0

import { getBasePath } from "@utils/BasePath";

// OpenPrintHQ's pages leave the page a person was on in the tab's own storage when they come here (the hub's
// session-guard.js); this portal is under the same name as they are.
const PAGE = "ophq-back";
const WENT = "ophq-back-at";

/** The page this tab came from, or the hub. Null under a name of its own, where the portal stays as Authelia made it. */
export function pageBefore(home?: string): null | string {
    try {
        const base = getBasePath();
        if (!home || base === "" || new URL(home).origin !== window.location.origin) return null;
        const page = window.sessionStorage.getItem(PAGE);
        const ours = page !== null && /^\/(?![/\\])[^\\]*$/.test(page) && !`${page}/`.startsWith(`${base}/`);
        return ours ? page : home;
    } catch {
        return null;
    }
}

let leaving: null | string = null;

/** Someone signed in in another tab: this one goes back too, instead of telling that they are signed in. At most once
 *  in ten seconds, so two servers that disagree never send a tab round. */
export function wayBack(home?: string): null | string {
    if (leaving) return leaving;
    try {
        if (Date.now() - Number(window.sessionStorage.getItem(WENT) ?? 0) < 10000) return null;
        leaving = pageBefore(home);
        if (leaving) window.sessionStorage.setItem(WENT, String(Date.now()));
        return leaving;
    } catch {
        return null;
    }
}
