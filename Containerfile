# Static SPA image: the app is plain HTML/CSS/JS with no build step, so this
# only copies the site into an unprivileged nginx (listens on 8080 as uid 101).
#
#   podman build -t easy-voting-frontend .
#
# The release version comes from the repository's VERSION file, passed as a
# build arg (the workflow reads it, a manual build passes it):
#
#   podman build --build-arg VERSION="$(cat VERSION)" -t easy-voting-frontend .
#
# The page reaches the Go API through the `api` query parameter, e.g.
#   http://localhost:8081/?v=ID1,ID2&api=http://localhost:8080&c=code
# Nothing is proxied: the browser talks to the backend directly, so the backend
# needs that origin in ALLOWED_ORIGINS (see compose.yaml at the repo root).

FROM nginxinc/nginx-unprivileged:1.31-alpine

# Also written to /VERSION below, so a running frontend can report which
# release it serves.
ARG VERSION=dev
LABEL org.opencontainers.image.version="${VERSION}"

COPY --chown=101:101 index.html /usr/share/nginx/html/index.html
COPY --chown=101:101 css /usr/share/nginx/html/css
COPY --chown=101:101 js /usr/share/nginx/html/js
# http://localhost:8081/VERSION — the same string the backend reports on
# /healthz, so both images of a release can be identified at runtime. The base
# image already runs as uid 101, which cannot write into its own web root, so
# this one step runs as root and hands the file to 101.
USER root
RUN printf '%s\n' "${VERSION}" > /usr/share/nginx/html/VERSION \
 && chown 101:101 /usr/share/nginx/html/VERSION
USER 101

EXPOSE 8080
