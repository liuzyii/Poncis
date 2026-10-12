# syntax=docker/dockerfile:1.7
# CI resolves both base images to immutable digests before building.
ARG NODE_IMAGE=node:24-alpine
ARG NGINX_IMAGE=nginx:1.28-alpine
FROM ${NODE_IMAGE} AS build
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --ignore-scripts
COPY frontend/index.html frontend/tsconfig.json frontend/vite.config.ts ./
COPY frontend/src ./src
COPY frontend/public ./public
RUN npm run build

FROM ${NGINX_IMAGE} AS runtime
ARG PONCIS_REVISION
RUN printf '%s\n' \
    'worker_processes 1;' \
    'pid /tmp/nginx.pid;' \
    'error_log /dev/stderr warn;' \
    'events { worker_connections 1024; }' \
    'http {' \
    '  include /etc/nginx/mime.types;' \
    '  default_type application/octet-stream;' \
    '  access_log /dev/stdout;' \
    '  sendfile on;' \
    '  keepalive_timeout 65;' \
    '  client_body_temp_path /tmp/client_temp;' \
    '  proxy_temp_path /tmp/proxy_temp;' \
    '  fastcgi_temp_path /tmp/fastcgi_temp;' \
    '  uwsgi_temp_path /tmp/uwsgi_temp;' \
    '  scgi_temp_path /tmp/scgi_temp;' \
    '  include /etc/nginx/conf.d/*.conf;' \
    '}' > /etc/nginx/nginx.conf
COPY deploy/nginx/production.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
RUN printf '%s' "$PONCIS_REVISION" | grep -Eq '^[0-9a-f]{40}$' \
    && printf '%s\n' "$PONCIS_REVISION" > /usr/share/nginx/html/poncis-revision.txt
USER nginx
EXPOSE 8080 8443
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8090/healthz || exit 1
# Bypass root-oriented template/IPv6 startup scripts; run the stock nginx binary.
ENTRYPOINT ["nginx"]
CMD ["-g", "daemon off;"]
