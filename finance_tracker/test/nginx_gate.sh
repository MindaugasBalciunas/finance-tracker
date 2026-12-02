#!/usr/bin/env bash
# Integration test for the web-password / passkey gate: the real nginx.conf and
# the way run.sh writes auth.conf, in front of the real server on a fresh
# database. Needs nginx, openssl, sqlite3, curl and a built server binary.
#   test/nginx_gate.sh <path-to-server-binary>
set -euo pipefail
BIN=$(realpath "$1")
HERE=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
trap 'kill $(cat "$T/server.pid" 2>/dev/null) 2>/dev/null; nginx -p "$T" -c "$T/main.conf" -s stop 2>/dev/null || true; rm -rf "$T"' EXIT

# Server on 8080 (nginx.conf proxies there), fresh database.
DB_PATH="$T/finance-v2.db" V1_DB_PATH=/nonexistent PORT=8080 "$BIN" > "$T/server.log" 2>&1 &
echo $! > "$T/server.pid"
for _ in $(seq 60); do curl -sf http://127.0.0.1:8080/api/health >/dev/null && break; sleep 0.5; done

# Site config as shipped, on a free port, with the password on.
mkdir -p "$T/html" "$T/logs"
echo '<!doctype html><title>app</title>' > "$T/html/index.html"
echo '{}' > "$T/html/manifest.webmanifest"
cp "$HERE/web/public/favicon.ico" "$T/html/favicon.ico"
printf 'admin:%s\n' "$(openssl passwd -apr1 secret)" > "$T/htpasswd"
printf 'satisfy any;\nauth_basic "Finance Tracker";\nauth_basic_user_file %s;\nauth_request /_gate;\n' "$T/htpasswd" > "$T/auth.conf"
printf 'auth_request /_gate_open;\n' > "$T/auth-open.conf"
sed -e "s#listen 80 default_server#listen 8088#" -e "s#/etc/nginx/auth.conf#$T/auth.conf#" -e "s#/etc/nginx/auth-open.conf#$T/auth-open.conf#" -e "s#/usr/share/nginx/html#$T/html#" \
  -e "s#access_log /dev/stdout#access_log $T/logs/access.log#" -e "s#error_log /dev/stderr warn#error_log $T/logs/error.log warn#" \
  "$HERE/nginx.conf" > "$T/site.conf"
cat > "$T/main.conf" <<CONF
pid $T/nginx.pid;
error_log $T/logs/error.log warn;
events {}
http {
  client_body_temp_path $T/body; proxy_temp_path $T/proxy; fastcgi_temp_path $T/fcgi; uwsgi_temp_path $T/uwsgi; scgi_temp_path $T/scgi;
  include $T/site.conf;
}
CONF
nginx -p "$T" -c "$T/main.conf"
sleep 0.5

B=http://127.0.0.1:8088
fail=0
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
expect() { # expect <want> <label> <curl args...>
  local want=$1 label=$2; shift 2
  local got; got=$(code "$@")
  if [ "$got" = "$want" ]; then echo "ok   $label ($got)"; else echo "FAIL $label: got $got, want $want"; fail=1; fi
}

echo "— no PIN, no passkey: the web password guards everything"
expect 401 "app without password" $B/
expect 200 "app with password" -u admin:secret $B/
expect 200 "icons stay public" $B/manifest.webmanifest
expect 200 "favicon.ico is public (connector icon)" $B/favicon.ico
curl -s -D - -o /dev/null $B/ | grep -qi '^www-authenticate: basic' && echo "ok   browser is asked for the password" || { echo "FAIL no Basic challenge"; fail=1; }

echo "— PIN set, still no passkey: unchanged"
curl -sf -u admin:secret -H 'Content-Type: application/json' -d '{"pin":"1234"}' $B/api/auth/pin/setup >/dev/null
expect 401 "app without password" $B/
expect 401 "status without password" $B/api/auth/status

echo "— passkey registered: fingerprint instead of the password"
sqlite3 "$T/finance-v2.db" "INSERT INTO webauthn_credentials(name,credential,created_at) VALUES('phone',x'00','x')"
expect 200 "app without password" $B/
expect 200 "lock screen status without password" $B/api/auth/status
got=$(code -X POST $B/api/auth/passkey/login/begin)
[ "$got" != 401 ] && echo "ok   passkey login reachable ($got)" || { echo "FAIL passkey login needs the password"; fail=1; }
expect 401 "data without a session" $B/api/overview
expect 401 "PIN login still needs the password" -X POST -H 'Content-Type: application/json' -d '{"pin":"1234"}' $B/api/auth/pin/login
# The 2.17.0 hole: raw paths that nginx decodes/merges/resolves to the PIN
# login or to data must not skip the password.
for p in '/%61pi/auth/pin/login' '//api/auth/pin/login' '/x/%2e%2e/api/auth/pin/login' '/x/../api/auth/pin/login' \
         '/api/auth/status/../pin/login' '/api/auth/status/%2e%2e/pin/login' '/api/auth/passkey/login/begin/../../pin/login' \
         '/assets/../api/auth/pin/login' '/assets/%2e%2e/api/overview' '/%61pi/overview' '/api/auth/status%2f..%2fpin%2flogin'; do
  got=$(code --path-as-is -X POST -H 'Content-Type: application/json' -d '{"pin":"1234"}' "$B$p")
  # 401 (password asked) or 400 (nginx rejects the path) are both refusals;
  # anything else means the request reached the app without the password.
  if [ "$got" = 401 ] || [ "$got" = 400 ]; then echo "ok   refused without password: $p ($got)"; else echo "FAIL $p got through: $got"; fail=1; fi
done
expect 401 "health (version) not public" $B/api/health
expect 200 "encoded spelling of a public path still works" --path-as-is "$B/api/auth/%73tatus"
curl -s -D - -o /dev/null -X POST $B/api/auth/pin/login | grep -qi '^www-authenticate: basic' && echo "ok   PIN login asks for the password" || { echo "FAIL PIN login gives no Basic challenge"; fail=1; }

echo "— after logging in: the session alone is enough"
curl -s -c "$T/jar" -u admin:secret -H 'Content-Type: application/json' -d '{"pin":"1234"}' $B/api/auth/pin/login >/dev/null
expect 200 "data with the session, no password" -b "$T/jar" $B/api/overview
expect 401 "a made-up session is refused" -b "ft_session=forged" $B/api/overview

echo "— AI apps: the MCP endpoint and its OAuth sign-in skip the password, nothing else"
expect 200 "authorization server metadata" $B/.well-known/oauth-authorization-server
expect 200 "protected resource metadata" $B/.well-known/oauth-protected-resource
curl -s -D - -o /dev/null -X POST -H 'Content-Type: application/json' -d '{}' $B/mcp | grep -qi '^www-authenticate: bearer resource_metadata' \
  && echo "ok   /mcp answers with the app's own Bearer challenge" || { echo "FAIL /mcp did not reach the app"; fail=1; }
expect 201 "client registration" -X POST -H 'Content-Type: application/json' -d '{"client_name":"Claude","redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}' $B/oauth/register
expect 400 "token endpoint (bad grant, but reached)" -X POST -d 'grant_type=x' $B/oauth/token
loc=$(curl -s -o /dev/null -w '%{redirect_url}' "$B/oauth/authorize?client_id=x&state=y")
case "$loc" in */#/connect\?client_id=x\&state=y) echo "ok   authorize hands over to the app";; *) echo "FAIL authorize redirect: $loc"; fail=1;; esac
expect 401 "connections list still needs the password" $B/api/oauth/grants
expect 401 "approving still needs the password" -X POST -H 'Content-Type: application/json' -d '{"allow":true}' $B/api/oauth/approve
for p in '/mcp/../api/overview' '/oauth/../api/overview' '/oauth/token/../../api/overview' '/.well-known/../api/overview' \
         '/.well-known/oauth-authorization-server/../../api/overview' '/%2e%2e/api/overview'; do
  got=$(code --path-as-is "$B$p")
  if [ "$got" = 401 ] || [ "$got" = 400 ] || [ "$got" = 404 ]; then echo "ok   refused without password: $p ($got)"; else echo "FAIL $p got through: $got"; fail=1; fi
done

echo "— sync download: one exact path skips the password, and only for the app's own token check"
curl -s -D - -o /dev/null $B/sync/backup.json | grep -qi '^www-authenticate: bearer realm="finance-tracker-sync"' \
  && echo "ok   /sync/backup.json answers with the app's sync-token challenge" || { echo "FAIL /sync/backup.json did not reach the app"; fail=1; }
expect 403 "sync download is GET only" -X POST $B/sync/backup.json
sync_realm() { curl -s -D - -o /dev/null --path-as-is "$1" | grep -qi '^www-authenticate: bearer realm="finance-tracker-sync"'; }
# Traversals out of the sync path must not reach the API without the password.
for p in '/sync/backup.json/../../api/overview' '/sync/../api/overview' '/sync/backup.json%2f..%2f..%2fapi%2foverview'; do
  got=$(code --path-as-is "$B$p")
  if { [ "$got" = 401 ] || [ "$got" = 400 ] || [ "$got" = 404 ]; } && ! sync_realm "$B$p"; then echo "ok   refused without password: $p ($got)"
  else echo "FAIL $p got through: $got"; fail=1; fi
done
# Neighbours fall to the app shell (open once a passkey exists), never to the sync handler.
for p in '/sync/other' '/sync/backup.json/x' '/sync/' '/sync/backup.jsonx'; do
  if sync_realm "$B$p"; then echo "FAIL $p reached the sync handler"; fail=1; else echo "ok   not the sync handler: $p"; fi
done

[ $fail = 0 ] && echo "nginx gate: all good" || { echo "nginx gate: FAILED"; tail -20 "$T/logs/error.log"; exit 1; }
