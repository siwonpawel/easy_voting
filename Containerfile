# Static SPA image: the app is plain HTML/CSS/JS with no build step, so this
# only copies the site into an unprivileged nginx (listens on 8080 as uid 101).
#
#   podman build -t easy-voting-frontend .
#
# The page reaches the Go API through the `api` query parameter, e.g.
#   http://localhost:8081/?v=ID1,ID2&api=http://localhost:8080&c=code
# Nothing is proxied: the browser talks to the backend directly, so the backend
# needs that origin in ALLOWED_ORIGINS (see compose.yaml at the repo root).

FROM nginxinc/nginx-unprivileged:1.31-alpine

COPY --chown=101:101 index.html /usr/share/nginx/html/index.html
COPY --chown=101:101 css /usr/share/nginx/html/css
COPY --chown=101:101 js /usr/share/nginx/html/js

EXPOSE 8080
