# The SPA, served by nginx, which also reverse-proxies /api and /auth to the
# warrant backend. Build context is this directory.
FROM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json* ./
RUN npm install
COPY . .
# The deployed version is baked into the bundle for the panel footer. CI passes
# the release tag; a local build says "dev".
ARG UI_VERSION=dev
ENV VITE_UI_VERSION=$UI_VERSION
RUN npm run build

FROM nginx:1.27-alpine
# 15-local-resolvers.envsh returns early unless this is set, so without it
# ${NGINX_LOCAL_RESOLVERS} reaches the config unsubstituted and nginx refuses to
# start on "host not found in resolver". Setting it is what lets the template
# resolve the backend per request instead of at startup.
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
# Where the API lives, resolved per request — see the template.
ENV WARRANT_UPSTREAM=warrant:8080
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
