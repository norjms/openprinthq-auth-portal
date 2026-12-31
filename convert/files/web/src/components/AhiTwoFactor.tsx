// SPDX-FileCopyrightText: 2026 James Norman
//
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";

// Two-factor sign-in is set up on the hub's own page, with recovery codes. Authelia's page for it leads there.
const AhiTwoFactor = function () {
    useEffect(() => {
        window.location.replace("/account/two-factor");
    }, []);

    return null;
};

export default AhiTwoFactor;
