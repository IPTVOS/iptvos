#!/bin/sh
# Seeds the demo stream (Big Buck Bunny HLS) and a test user via the admin API.
# Usage: ./scripts/seed.sh [panel_url] [admin_token]
set -eu
PANEL="${1:-http://127.0.0.1:8080}"
TOKEN="${2:-${ADMIN_TOKEN:-admin-dev-token}}"

echo "Creating stream..."
curl -sS -X POST "$PANEL/api/admin/streams" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"Big Buck Bunny","stream_slug":"bigbuckbunny","source_url":"https://test-streams.mux.dev/x36xhzz/url_0/193039199_mp4_h264_aac_hd_7.m3u8","stream_type":"live","category":"Demo"}'
echo

echo "Creating user..."
curl -sS -X POST "$PANEL/api/admin/lines" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"username":"testuser","password":"testpass","max_connections":1,"exp_days":30,"lang_preference":"en"}'
echo

echo
echo "M3U: $PANEL/get.php?username=testuser&password=testpass&type=m3u_plus&output=ts"
echo "Web player: $PANEL/"
