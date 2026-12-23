// SPDX-FileCopyrightText: 2026 James Norman
//
// SPDX-License-Identifier: Apache-2.0

import { getBasePath } from "@utils/BasePath";

// Someone signs in, in one of several tabs that wait here: every other one goes back to the page it was on, or to the
// hub, instead of telling that they are signed in. OpenPrintHQ's pages leave that page in the tab's own storage when
// they sign out (the hub's session-guard.js); this portal is under the same name as they are. Under a name of its own
// it stays as Authelia made it. At most once in ten seconds, so two servers that disagree never send a tab round.
const PAGE = "ophq-back";
const WENT = "ophq-back-at";

let leaving: null | string = null;

export function wayBack(home?: string): null | string {
    if (leaving) return leaving;
    try {
        const base = getBasePath();
        if (!home || base === "" || new URL(home).origin !== window.location.origin) return null;
        if (Date.now() - Number(window.sessionStorage.getItem(WENT) ?? 0) < 10000) return null;
        const page = window.sessionStorage.getItem(PAGE);
        window.sessionStorage.setItem(WENT, String(Date.now()));
        const ours = page !== null && /^\/(?![/\\])[^\\]*$/.test(page) && !`${page}/`.startsWith(`${base}/`);
        leaving = ours ? page : home;
        return leaving;
    } catch {
        return null;
    }
}
