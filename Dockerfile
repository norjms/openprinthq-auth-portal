# openprinthq-auth-portal: an Authelia release with its web portal converted for OpenPrintHQ by convert/convert.py.
#
# The releases come from upstream.env (passed as build arguments by the maintainer's build script): each tag is
# fetched and must be the commit named there, so a moved tag fails the build instead of changing what is built.
# The image is the official Authelia image of the same release with one file changed: the binary, rebuilt from
# the same source with the converted portal embedded in it.

ARG AUTHELIA_IMAGE
FROM ${AUTHELIA_IMAGE} AS official

# The portal stages (ui, convert, web) make files that do not depend on the CPU, so they run on the build machine
# itself; under emulation the portal's Vite build can stall. The Go binary and the final image are per platform.

FROM --platform=$BUILDPLATFORM node:22-alpine AS ui
ARG OPENPRINTHQ_UI_REPO
ARG OPENPRINTHQ_UI_VERSION
ARG OPENPRINTHQ_UI_COMMIT
RUN apk add --no-cache git
RUN test -n "$OPENPRINTHQ_UI_VERSION" && test -n "$OPENPRINTHQ_UI_COMMIT" \
 && git clone -q --depth 1 --branch "$OPENPRINTHQ_UI_VERSION" "$OPENPRINTHQ_UI_REPO" /ui-repo \
 && test "$(git -C /ui-repo rev-parse HEAD)" = "$OPENPRINTHQ_UI_COMMIT" \
 && mv /ui-repo/ui /ui && rm -rf /ui-repo \
 && cd /ui && npm ci --omit=dev --omit=peer --ignore-scripts --no-audit --no-fund

FROM --platform=$BUILDPLATFORM python:3.12-alpine AS convert
ARG AUTHELIA_REPO
ARG AUTHELIA_VERSION
ARG AUTHELIA_COMMIT
RUN apk add --no-cache git
RUN test -n "$AUTHELIA_VERSION" && test -n "$AUTHELIA_COMMIT" \
 && git clone -q --depth 1 --branch "$AUTHELIA_VERSION" "$AUTHELIA_REPO" /src \
 && test "$(git -C /src rev-parse HEAD)" = "$AUTHELIA_COMMIT" \
 && rm -rf /src/.git /src/docs
COPY --from=ui /ui /ui
COPY convert /convert
RUN python3 /convert/convert.py /src /ui

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
COPY --from=convert /src /src
WORKDIR /src/web
RUN npm install -g --no-audit --no-fund pnpm@12 \
 && pnpm install --frozen-lockfile --ignore-scripts
# The added and changed files are put in the portal's own code style, then the portal is built, type-checked
# and linted by its own build (a remaining problem fails it here).
RUN pnpm exec eslint --fix src/components/Ahi*.tsx src/hooks/Ahi*.ts src/views/Denied src/layouts \
      src/App.tsx src/views/LoginPortal/FirstFactor/FirstFactorForm.tsx src/views/LoginPortal/LoginPortal.tsx \
      src/views/ConsentPortal/OpenIDConnect/DecisionFormView.tsx > /dev/null || true \
 && pnpm build
# The API's documentation pages, as Authelia's own build adds them (cmd/authelia-scripts): its api/ folder and
# swagger-ui's files at the version that release names.
RUN apk add --no-cache tar \
 && v="$(sed -n 's/^[[:space:]]*versionSwaggerUI[[:space:]]*=[[:space:]]*"\([0-9.]*\)"$/\1/p' /src/cmd/authelia-scripts/cmd/gen.go)" \
 && test -n "$v" \
 && cp -r /src/api /src/internal/server/public_html \
 && wget -qO /tmp/swagger.tgz "https://github.com/swagger-api/swagger-ui/archive/v$v.tar.gz" \
 && tar -C /src/internal/server/public_html/api --exclude=index.html --exclude='*.map' --exclude='*-es-*' \
      --strip-components=2 -xzf /tmp/swagger.tgz "swagger-ui-$v/dist" \
 && test -s /src/internal/server/public_html/api/index.html && test -s /src/internal/server/public_html/index.html

# glibc, as the official image is: the binary is linked like the one it replaces.
FROM golang:1.27 AS binary
ARG AUTHELIA_VERSION
ARG AUTHELIA_COMMIT
ENV GOTOOLCHAIN=auto CGO_ENABLED=1 \
    CGO_CPPFLAGS="-D_FORTIFY_SOURCE=2 -fstack-protector-strong" CGO_LDFLAGS="-Wl,-z,relro,-z,now"
COPY --from=web /src /src
WORKDIR /src
# Libraries with known weaknesses that this Authelia release still names, at the first versions with the fixes. Drop a
# line once an Authelia release asks for that version or a newer one. Its go.mod also holds x/net at one version.
RUN go mod edit -replace golang.org/x/net=golang.org/x/net@v0.65.0 \
 && go get golang.org/x/net@v0.65.0 github.com/klauspost/compress@v1.20.2 && go mod tidy && go mod download
# When a session ends and who is asked for a code are OpenPrintHQ's (convert.py, steps 5 and 6), and so are their tests. Authelia's own session tests make
# signed in sessions with no time of signing in, which are over by these rules.
RUN go test -run OpenPrintHQ -v ./internal/session/ ./internal/handlers/ && go vet ./internal/handlers/
RUN x=github.com/authelia/authelia/v4/internal/utils \
 && go build -buildmode=pie -trimpath -o /authelia \
      -ldflags "-linkmode=external -s -w -X '$x.BuildTag=$AUTHELIA_VERSION' -X '$x.BuildCommit=$AUTHELIA_COMMIT' -X '$x.BuildBranch=master' -X '$x.BuildState=tagged clean' -X '$x.BuildExtra=openprinthq'" \
      ./cmd/authelia/ \
 && /authelia --version

# The official image holds a few of Ubuntu's libraries and no package manager to update them. The same files, from the
# same Ubuntu release with its updates; one that Ubuntu no longer has by that name stays as it is. A new date brings
# newer ones in: the scan for known vulnerabilities says when.
FROM ubuntu:26.04 AS system
ARG OS_UPDATES=2026-12-28
COPY --from=official /etc/os-release /usr/lib/ /official/
COPY --from=official /usr/bin/wget /official/wget
RUN . /official/os-release && [ "$VERSION_ID" = "$(. /etc/os-release && echo "$VERSION_ID")" ] \
 && apt-get update && apt-get -y upgrade \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends wget libpsl5t64 libuuid1 libpcre2-8-0 zlib1g \
 && cd /official && find . -type f -name 'lib*.so.*' | while read -r f; do \
      if [ -f "/usr/lib/$f" ]; then install -D -m "$(stat -c %a "/usr/lib/$f")" "/usr/lib/$f" "/out/usr/lib/$f"; fi; done \
 && install -D -m 755 /usr/bin/wget /out/usr/bin/wget && ls -R /out

FROM official
ARG AUTHELIA_VERSION
COPY --from=system /out/ /
COPY --from=binary /authelia /app/authelia
# The rebuilt binary must run in the official image as it is.
RUN ["/app/authelia", "--version"]
COPY LICENSE NOTICE /app/openprinthq-auth-portal/
COPY --from=convert /src/web/src/ahi/fonts/*-LICENSE.txt /app/openprinthq-auth-portal/fonts/
LABEL org.opencontainers.image.title="openprinthq-auth-portal" \
      org.opencontainers.image.description="OpenPrintHQ's sign-in: Authelia ${AUTHELIA_VERSION} with its portal in the OpenPrintHQ look" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${AUTHELIA_VERSION}"
