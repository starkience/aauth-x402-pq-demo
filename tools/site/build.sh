#!/bin/sh
# Builds the static copy of the demo page for a static host (Vercel), pointed
# at the demo server's API. The server must list this site's origin in
# ALLOWED_ORIGINS.
#
#   tools/site/build.sh https://api.example.up.railway.app [out-dir]
#   (cd dist/site && vercel deploy --prod)   # deploy
#
# Output: index.html (api-base set), static/app.css, static/app.js and a
# vercel.json with the same security headers as the server, connect-src
# limited to the API.
set -eu
api=${1:?usage: build.sh https://api-origin [out-dir]}
out=${2:-dist/site}
case "$api" in
  https://*|http://127.0.0.1:*|http://localhost:*) ;;
  *) echo "API origin must be https://... (http only for localhost)" >&2; exit 1 ;;
esac
api=${api%/}
case "${api#*://}" in
  */*|*\"*|*\'*|*\ *) echo "API origin must be scheme and host only" >&2; exit 1 ;;
esac
root=$(cd "$(dirname "$0")/../.." && pwd)
web="$root/internal/ui/web"
# keep the Vercel project link (.vercel) across rebuilds
mkdir -p "$out"
find "$out" -mindepth 1 -maxdepth 1 ! -name .vercel ! -name .gitignore -exec rm -rf {} +
mkdir -p "$out/static"
cp "$web/app.css" "$web/app.js" "$out/static/"
sed "s|<meta name=\"api-base\" content=\"\">|<meta name=\"api-base\" content=\"$api\">|" "$web/index.html" > "$out/index.html"
grep -q "content=\"$api\"" "$out/index.html" || { echo "api-base meta not found in index.html" >&2; exit 1; }
cat > "$out/vercel.json" <<JSON
{
  "headers": [
    {
      "source": "/(.*)",
      "headers": [
        { "key": "Content-Security-Policy", "value": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src $api; frame-ancestors 'none'; base-uri 'none'; form-action 'self'" },
        { "key": "X-Content-Type-Options", "value": "nosniff" },
        { "key": "X-Frame-Options", "value": "DENY" },
        { "key": "Referrer-Policy", "value": "no-referrer" },
        { "key": "Cache-Control", "value": "no-cache" }
      ]
    }
  ]
}
JSON
echo "built $out for API $api"
