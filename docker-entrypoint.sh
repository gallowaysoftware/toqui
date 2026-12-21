#!/bin/sh
set -e

# Generate runtime config from environment variables.
# This runs at container startup, so secrets from Cloud Run env vars
# (sourced from Secret Manager) are injected here — never baked into
# the Docker image or static JS bundles.
cat > /usr/share/nginx/html/config.json <<EOF
{
  "apiUrl": "${EXPO_PUBLIC_API_URL:-http://localhost:8090}",
  "googleClientId": "${GOOGLE_CLIENT_ID:-}",
  "publicUrl": "${EXPO_PUBLIC_PUBLIC_URL:-}"
}
EOF

# The CSP's connect-src must name the API's origin, or the browser blocks
# every API call. The origin is spliced into nginx config, so it must be a
# bare scheme://host[:port] on one line.
api_url="${EXPO_PUBLIC_API_URL:-http://localhost:8090}"
case "$api_url" in
  *"
"*) echo "EXPO_PUBLIC_API_URL must be a single line" >&2; exit 1 ;;
esac
api_origin=$(printf '%s' "$api_url" | sed -E 's#^(https?://[^/?#]+).*#\1#')
if ! printf '%s' "$api_origin" | grep -Eq '^https?://[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$'; then
  echo "EXPO_PUBLIC_API_URL must be an http(s) URL with a hostname, got: ${api_url}" >&2
  exit 1
fi
sed "s#__API_ORIGIN__#${api_origin}#" /etc/nginx/security-headers.conf.template > /etc/nginx/security-headers.conf

# Start nginx
exec nginx -g 'daemon off;'
