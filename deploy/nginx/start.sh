#!/bin/sh
set -eu
export LC_ALL=C
PONCIS_SITE_HOST=${APP_PUBLIC_URL#https://}
case "$PONCIS_SITE_HOST" in
    ''|*[!A-Za-z0-9.-]*) echo 'Invalid site hostname' >&2; exit 1 ;;
esac
test "$APP_PUBLIC_URL" = "https://$PONCIS_SITE_HOST"
export PONCIS_SITE_HOST
envsubst '${PONCIS_SITE_HOST}' < /etc/nginx/poncis-site.template > /tmp/poncis-site.conf
exec nginx "$@"
