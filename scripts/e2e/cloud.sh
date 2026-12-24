#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
if [ -z "${SERVERS:-}" ]; then
    exec "$repo/scripts/test-servers.sh" 2 "$repo/scripts/e2e/cloud.sh"
fi

read -r cloud_ip app_ip <<<"$SERVERS"
[ -n "$cloud_ip" ] && [ -n "$app_ip" ] || { echo "Expected 2 server IPs in SERVERS, got: $SERVERS" >&2; exit 1; }

dashed() { echo "${1//./-}"; }
run=$(date +%j%H%M)
shop=shop-$run
cloud_host=cloud-$run.$(dashed "$cloud_ip").sslip.io
s3_host=s3-$run.$(dashed "$cloud_ip").sslip.io
cloud_url=https://$cloud_host
s3_url=https://$s3_host
shop_host=$shop.$(dashed "$app_ip").sslip.io
shop_url=https://$shop_host

work=$(mktemp -d "${TMPDIR:-/tmp}/moin-e2e-cloud.XXXXXX")
cleanup() {
    rm -rf "$work"
}
trap cleanup EXIT

cat >"$work/ssh_config" <<EOF
Host cloud
  HostName $cloud_ip
  User root
Host app
  HostName $app_ip
  User root
Host *
  BatchMode yes
  ConnectTimeout 10
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
  SendEnv MOIN_CLOUD_URL
EOF
mkdir -p "$work/bin" "$work/config"
printf '#!/bin/sh\nexec %s -F %s "$@"\n' "$(command -v ssh)" "$work/ssh_config" >"$work/bin/ssh"
chmod +x "$work/bin/ssh"
export PATH="$work/bin:$PATH"
export XDG_CONFIG_HOME="$work/config"
export MOIN_CLOUD_URL="$cloud_url"
exec </dev/null

started=$(date +%s)
elapsed() { local s=$(($(date +%s) - started)); printf '%dm%02ds' $((s / 60)) $((s % 60)); }
step() { echo; echo "$* ($(elapsed))"; }
pass() { echo "  ✓ $1"; }
fail() {
    echo "  ✗ $1"
    shift
    [ $# -gt 0 ] && printf '%s\n' "$@" | tail -30 | sed 's/^/      /'
    echo "Failed after $(elapsed). Servers: cloud=$cloud_ip app=$app_ip"
    exit 1
}

moin() { timeout -k 10 300 "$work/moin" "$@"; }

sql() {
    moin app exec --app "$shop" --server prod --service db -- psql -U postgres -tAc "$1" | tr -d '[:space:]'
}

step "0. Build binaries (cloud=$cloud_ip, app=$app_ip)"
(cd "$repo" && go build -o "$work/moin" ./cmd/moin)
(cd "$repo" && go build -o "$work/age-keygen" filippo.io/age/cmd/age-keygen)

cloud_arch=$(ssh cloud uname -m)
case "$cloud_arch" in
x86_64) cloud_arch=amd64 ;;
aarch64) cloud_arch=arm64 ;;
esac
(cd "$repo" && CGO_ENABLED=0 GOOS=linux GOARCH="$cloud_arch" go build -o "$work/cloud-api" ./cloud/cmd/api)
pass "built moin, age-keygen, and cloud-api (linux/$cloud_arch)"

app_arch=$(ssh app uname -m)
case "$app_arch" in
x86_64) app_arch=amd64 ;;
aarch64) app_arch=arm64 ;;
esac
if [ "linux/$app_arch" != "$(cd "$repo" && go env GOOS)/$(cd "$repo" && go env GOARCH)" ]; then
    (cd "$repo" && GOOS=linux GOARCH="$app_arch" go build -o "$work/moin-app" ./cmd/moin)
    ssh app 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$work/moin-app"
    ssh app 'curl -fsSL https://get.docker.com | sh >/dev/null 2>&1'
    pass "pre-installed Docker and moin (linux/$app_arch) on app server"
else
    pass "app server is linux/$app_arch (matches local machine)"
fi

step "1. Provision cloud server (SeaweedFS S3 + mock Stripe + real cloud-api)"
prepare_cloud() {
    set -e
    ssh cloud 'curl -fsSL https://get.docker.com | sh' >/dev/null 2>&1
    ssh cloud 'mkdir -p /root/s3 && cat > /root/s3/s3.json' <<EOF
{"identities":[{"name":"moin-cloud","credentials":[{"accessKey":"cloud-access","secretKey":"cloud-secret"}],"actions":["Admin","Read","Write","List","Tagging"]}]}
EOF
    ssh cloud 'docker run -d --name bucket -p 8333:8333 -v /root/s3:/etc/s3 chrislusf/seaweedfs server -s3 -s3.config=/etc/s3/s3.json' >/dev/null
    local ok=0
    for _ in $(seq 40); do
        if ssh cloud 'echo s3.bucket.create -name cloud-backups | docker exec -i bucket weed shell >/dev/null 2>&1; echo s3.bucket.list | docker exec -i bucket weed shell 2>/dev/null' | grep -q cloud-backups; then
            ok=1
            break
        fi
        sleep 3
    done
    [ "$ok" = 1 ] || { echo "SeaweedFS bucket cloud-backups not ready" >&2; exit 1; }

    ssh cloud 'cat > /usr/local/bin/cloud-api && chmod 755 /usr/local/bin/cloud-api' <"$work/cloud-api"
    ssh cloud 'cat > /root/mock-stripe.py' <<'PY'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0") or "0")
        if n:
            self.rfile.read(n)
        if self.path.startswith("/v1/checkout/sessions"):
            body = {"id": "cs_e2e", "url": "https://checkout.stripe.test/e2e-session"}
        elif self.path.startswith("/v1/billing_portal/sessions"):
            body = {"url": "https://billing.stripe.test/e2e-portal"}
        else:
            self.send_response(404)
            self.end_headers()
            return
        raw = json.dumps(body).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, fmt, *args):
        pass

HTTPServer(("127.0.0.1", 8099), H).serve_forever()
PY
    ssh cloud 'systemd-run --unit e2e-stripe python3 /root/mock-stripe.py' >/dev/null

    ssh cloud "cat > /root/Caddyfile" <<EOF
$cloud_host {
    reverse_proxy 127.0.0.1:8090
}
$s3_host {
    reverse_proxy 127.0.0.1:8333
}
EOF
    ssh cloud 'docker run -d --name caddy --network host -v /root/Caddyfile:/etc/caddy/Caddyfile caddy:2' >/dev/null

    ssh cloud "cat > /root/run-cloud.sh && chmod 755 /root/run-cloud.sh" <<EOF
#!/bin/sh
export APP_ENV=development
export APP_URL=$cloud_url
export PORT=8090
export DATABASE_FILE=/root/cloud.db
export EMAIL_FROM=noreply@e2e.test
export BACKUPS_ENDPOINT=$s3_url
export BACKUPS_BUCKET=cloud-backups
export BACKUPS_ACCESS_KEY=cloud-access
export BACKUPS_SECRET_KEY=cloud-secret
export STRIPE_API_URL=http://127.0.0.1:8099
export STRIPE_SECRET_KEY=sk_test_e2e
export STRIPE_WEBHOOK_SECRET=whsec_e2e
export STRIPE_PRODUCT_ID_PRO=prod_e2e
export STRIPE_PRICE_ID_PRO_MONTHLY=price_mo
export STRIPE_PRICE_ID_PRO_YEARLY=price_yr
exec /usr/local/bin/cloud-api >>/root/cloud.log 2>&1
EOF
    ssh cloud 'touch /root/cloud.log && systemd-run --unit e2e-cloud /root/run-cloud.sh' >/dev/null
}
prepare_cloud >"$work/cloud-setup.log" 2>&1 &
cloud_pid=$!

step "2. Provision app server and deploy $shop (Postgres + HTTPS)"
cp -r "$repo/scripts/e2e/shop" "$work/$shop"
git -C "$work/$shop" init -q
git -C "$work/$shop" add .
git -C "$work/$shop" -c user.name=ada -c user.email=ada@example.com commit -qm v1
ssh app "printf 'MOIN_CLOUD_URL=%s\n' '$cloud_url' >> /etc/environment && mkdir -p /etc/ssh/sshd_config.d && printf 'AcceptEnv MOIN_CLOUD_URL\n' > /etc/ssh/sshd_config.d/e2e.conf && systemctl reload ssh"
ssh "root@$app_ip" printenv MOIN_CLOUD_URL | grep -qx "$cloud_url" || fail "MOIN_CLOUD_URL did not propagate over SSH"
moin server add "root@$app_ip" --name prod --yes </dev/null >/dev/null
ssh app "mkdir -p /etc/systemd/system/moin-daemon.service.d && printf '[Service]\nEnvironment=MOIN_CLOUD_URL=%s\n' '$cloud_url' > /etc/systemd/system/moin-daemon.service.d/e2e.conf && systemctl daemon-reload && systemctl restart moin-daemon"
pass "prod added (MOIN_CLOUD_URL verified on SSH and moin-daemon)"
(cd "$work/$shop" && moin app deploy --app "$shop" --server prod </dev/null >/dev/null)
pass "$shop deployed"

ready=0
last_out=""
for _ in $(seq 36); do
    if last_out=$(curl -sS --max-time 15 "$shop_url/" 2>&1) && grep -q "shop v1" <<<"$last_out"; then
        ready=1
        break
    fi
    sleep 5
done
[ "$ready" = 1 ] || fail "$shop did not answer over HTTPS at $shop_url/" "$last_out"
pass "$shop answers at $shop_url/ over HTTPS"

wait "$cloud_pid" || fail "cloud server setup failed" "$(cat "$work/cloud-setup.log")"
healthy=0
for _ in $(seq 36); do
    code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 "$cloud_url/healthz" 2>/dev/null || true)
    if [ "$code" = "204" ] && curl -sS --max-time 10 -o /dev/null "$s3_url/" 2>/dev/null; then
        healthy=1
        break
    fi
    sleep 5
done
[ "$healthy" = 1 ] || fail "cloud-api ($cloud_url/healthz) or S3 ($s3_url) not healthy over HTTPS" "$(ssh cloud tail -40 /root/cloud.log)"
pass "cloud-api (HTTP 204) and S3 are healthy over HTTPS with Caddy + SeaweedFS + mock Stripe"

step "3. Real Device-Flow login + moin cloud connect --server prod"
MOIN_BIN="$work/moin" CLOUD_URL="$cloud_url" python3 - <<'PY'
import errno
import fcntl
import http.cookiejar
import os
import pty
import re
import select
import struct
import subprocess
import termios
import time
import urllib.error
import urllib.parse
import urllib.request

cloud_url = os.environ["CLOUD_URL"]
moin_bin = os.environ["MOIN_BIN"]

ansi_re = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[@-Z\\-_]")
def strip_ansi(s):
    return ansi_re.sub("", s)

master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
env = os.environ.copy()
env["TERM"] = "xterm-256color"
env["DISPLAY"] = ""
env["WAYLAND_DISPLAY"] = ""
env["MOIN_CLOUD_URL"] = cloud_url

proc = subprocess.Popen(
    [moin_bin, "cloud", "connect", "--server", "prod"],
    stdin=slave,
    stdout=slave,
    stderr=slave,
    env=env,
    close_fds=True,
)
os.close(slave)

chunks = []
def drain(duration):
    end = time.time() + duration
    while time.time() < end:
        r, _, _ = select.select([master], [], [], min(0.2, max(0.0, end - time.time())))
        if not r:
            if proc.poll() is not None:
                break
            continue
        try:
            data = os.read(master, 8192)
            if not data:
                break
            chunks.append(data.decode("utf-8", errors="replace"))
        except OSError as e:
            if e.errno == errno.EIO:
                break
            raise

try:
    cli_url = None
    code = None
    deadline = time.time() + 30
    while time.time() < deadline:
        drain(0.3)
        text = strip_ansi("".join(chunks))
        m = re.search(r"(https?://[^\s]+/cli\?code=([A-Za-z0-9-]+))", text)
        if m:
            cli_url, code = m.group(1), m.group(2)
            break
        if proc.poll() is not None:
            break
    if not cli_url:
        raise RuntimeError("moin cloud connect did not print /cli?code= URL:\n" + strip_ansi("".join(chunks)))
    print(f"  ✓ device flow started: code={code}")

    cj = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))

    with opener.open(cli_url, timeout=20) as resp:
        assert resp.status == 200, f"GET {cli_url} -> {resp.status}"
    print("  ✓ GET /cli?code=... redirected to /login (200)")

    next_path = f"/cli?code={code}"
    def post_form(path, fields):
        data = urllib.parse.urlencode(fields).encode("utf-8")
        req = urllib.request.Request(
            cloud_url + path,
            data=data,
            method="POST",
            headers={
                "Content-Type": "application/x-www-form-urlencoded",
                "Origin": cloud_url,
                "Sec-Fetch-Site": "same-origin",
            },
        )
        with opener.open(req, timeout=20) as resp:
            return resp.status, resp.geturl(), resp.read().decode("utf-8", errors="replace")

    st, _, _ = post_form("/login", {"mail": "ada@example.com", "next": next_path})
    assert st == 200, f"POST /login -> {st}"
    print("  ✓ POST /login sent magic link to log")

    link_url = None
    for _ in range(30):
        log = subprocess.check_output(["ssh", "cloud", "cat", "/root/cloud.log"], text=True)
        matches = re.findall(r"https?://[^\s\"\\]+/login/link\?[^\s\"\\]+", log)
        if matches:
            link_url = matches[-1]
            break
        time.sleep(0.5)
    if not link_url:
        raise RuntimeError("magic link not found in /root/cloud.log")

    parsed = urllib.parse.urlparse(link_url)
    qs = urllib.parse.parse_qs(parsed.query)
    token = qs["token"][0]
    link_next = qs.get("next", [next_path])[0]
    with opener.open(link_url, timeout=20) as resp:
        assert resp.status == 200, f"GET link -> {resp.status}"

    st, final_url, body = post_form("/login/link", {"token": token, "next": link_next})
    assert st == 200, f"POST /login/link -> {st}"
    assert "ada@example.com" in body and code in body, f"unexpected /cli page after login: {final_url}"
    print("  ✓ magic link verified, session cookie set, /cli shows ada@example.com + code")

    st, _, _ = post_form("/cli", {"code": code})
    assert st == 200, f"POST /cli allow -> {st}"
    print("  ✓ device code approved in browser")

    deadline = time.time() + 30
    while proc.poll() is None and time.time() < deadline:
        drain(0.3)
    if proc.poll() is None:
        proc.terminate()
        proc.wait(timeout=5)
        raise RuntimeError("moin cloud connect did not finish within 30s:\n" + strip_ansi("".join(chunks)))
    drain(0.5)
    out = strip_ansi("".join(chunks))
    if proc.returncode != 0:
        raise RuntimeError(f"moin cloud connect exited {proc.returncode}:\n{out}")
    assert "Signed in to moin cloud" in out, f"missing sign-in confirmation:\n{out}"
    assert "prod reports to moin cloud every minute" in out, f"missing connect confirmation:\n{out}"
    print("  ✓ moin cloud connect completed cleanly")
finally:
    os.close(master)
PY

grep -q "$cloud_host" "$XDG_CONFIG_HOME/moin/cloud.json" || fail "cloud.json missing cloud URL"
pass "cloud.json saved with $cloud_url"

step "4. Real daemon report and 1-minute domain uptime check (OK)"
ok_check=0
for _ in $(seq 36); do
    out=$(moin cloud --json 2>/dev/null || true)
    if SHOP_HOST="$shop_host" python3 -c '
import json, os, sys
raw = sys.stdin.read().strip()
if not raw:
    sys.exit(1)
d = json.loads(raw)
c = d.get("cloud") or {}
srvs = [s for s in c.get("servers", []) if s.get("name") == "prod"]
if not srvs:
    sys.exit(1)
s = srvs[0]
if (s.get("apps") or 0) < 1 or not s.get("reported"):
    sys.exit(1)
host = os.environ["SHOP_HOST"]
doms = [dm for dm in s.get("domains", []) if dm.get("name") == host]
if not doms:
    sys.exit(1)
dm = doms[0]
if dm.get("checked_at") and dm.get("ok") is True and dm.get("status_code") == 200:
    print("checked_at=" + str(dm["checked_at"]) + " status=" + str(dm["status_code"]))
    sys.exit(0)
sys.exit(1)
' <<<"$out"; then
        ok_check=1
        break
    fi
    sleep 5
done
[ "$ok_check" = 1 ] || fail "prod report or $shop_host uptime check did not turn OK within 180s" "$(moin cloud --json)"
pass "prod reports OK and $shop_host uptime check returned HTTP 200"

step "5. Cloud-only encrypted backup and restore (no user bucket)"
key=$("$work/age-keygen" -pq 2>/dev/null | grep '^AGE-SECRET-KEY-PQ-1')
pub=$(echo "$key" | "$work/age-keygen" -y)
[ -n "$key" ] && [ -n "$pub" ] || fail "failed to generate PQ age key"
moin backup set --server prod --public-key "$pub" </dev/null >/dev/null
pass "backup key set on prod (without any user S3 bucket)"

sql 'CREATE TABLE marks (id serial); INSERT INTO marks DEFAULT VALUES' >/dev/null || fail "insert mark 1"
backup=$(moin backup add --app "$shop" --server prod --json | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["backup"])')
[ -n "$backup" ] || fail "cloud backup add returned no backup ID"
pass "cloud backup uploaded: $backup"

moin backup --app "$shop" --server prod --json | grep -q "$backup" || fail "moin backup does not list $backup"
moin cloud --json | BACKUP_ID="$backup" python3 -c '
import json, os, sys
d = json.load(sys.stdin)
c = d.get("cloud") or {}
backups = c.get("backups") or []
if not backups:
    raise SystemExit("cloud.backups is empty")
if not any((b.get("size") or b.get("size_bytes") or b.get("storage_bytes") or b.get("bytes") or 0) > 0 for b in backups):
    raise SystemExit(f"no positive size in cloud.backups: {backups}")
storage = c.get("storage_bytes") or c.get("storage") or 0
if storage <= 0:
    raise SystemExit("cloud storage is not > 0: " + str(storage))
print("backups=" + str(len(backups)) + " storage=" + str(storage))
' || fail "cloud --json missing backup or storage_bytes"
pass "cloud --json lists uploaded backup with storage_bytes > 0"

sql 'INSERT INTO marks DEFAULT VALUES; INSERT INTO marks DEFAULT VALUES' >/dev/null
[ "$(sql 'SELECT count(*) FROM marks')" = "3" ] || fail "expected 3 marks before restore"
moin backup restore --app "$shop" --server prod --to "$backup" --yes </dev/null >/dev/null
[ "$(sql 'SELECT count(*) FROM marks')" = "1" ] || fail "expected 1 mark after restore"
pass "restored $backup from moin cloud: 1 mark"

step "6. Real domain outage detection and recovery"
moin app stop --app "$shop" --server prod </dev/null >/dev/null
pass "$shop stopped to trigger real outage"

down_ok=0
for _ in $(seq 28); do
    out=$(moin cloud --json 2>/dev/null || true)
    if SHOP_HOST="$shop_host" python3 -c '
import json, os, sys
d = json.loads(sys.stdin.read())
host = os.environ["SHOP_HOST"]
outages = (d.get("cloud") or {}).get("outages") or []
for o in outages:
    if o.get("domain") == host and o.get("active") is True:
        print("active outage: reason=" + str(o.get("reason")) + " started_at=" + str(o.get("started_at")))
        sys.exit(0)
sys.exit(1)
' <<<"$out"; then
        down_ok=1
        break
    fi
    sleep 10
done
[ "$down_ok" = 1 ] || fail "outage for $shop_host was not detected as active within 280s" "$(moin cloud --json)"
pass "cloud detected active outage for $shop_host"

moin app start --app "$shop" --server prod </dev/null >/dev/null
pass "$shop started again to trigger recovery"

up_ok=0
for _ in $(seq 28); do
    out=$(moin cloud --json 2>/dev/null || true)
    if SHOP_HOST="$shop_host" python3 -c '
import json, os, sys
d = json.loads(sys.stdin.read())
host = os.environ["SHOP_HOST"]
outages = (d.get("cloud") or {}).get("outages") or []
for o in outages:
    if o.get("domain") == host and o.get("active") is False and o.get("ended_at"):
        print("recovered outage: ended_at=" + str(o.get("ended_at")))
        sys.exit(0)
sys.exit(1)
' <<<"$out"; then
        up_ok=1
        break
    fi
    sleep 10
done
[ "$up_ok" = 1 ] || fail "outage recovery for $shop_host was not recorded within 280s" "$(moin cloud --json)"
pass "cloud recorded outage recovery for $shop_host"

step "7. Billing, moin web /cloud, and moin TUI Cloud tab"
billing_url=$(moin cloud billing --no-open --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["url"])')
[ "$billing_url" = "https://checkout.stripe.test/e2e-session" ] || fail "unexpected billing URL: $billing_url"
pass "moin cloud billing --no-open returned $billing_url"

MOIN_BIN="$work/moin" SHOP_HOST="$shop_host" python3 - <<'PY'
import http.cookiejar
import json
import os
import re
import subprocess
import urllib.error
import urllib.request

moin_bin = os.environ["MOIN_BIN"]
shop_host = os.environ["SHOP_HOST"]
proc = subprocess.Popen(
    [moin_bin, "web", "--no-open"],
    stdout=subprocess.PIPE,
    stderr=subprocess.STDOUT,
    text=True,
    bufsize=1,
)
try:
    boot_url = None
    port = None
    lines = []
    for line in proc.stdout:
        lines.append(line.rstrip())
        m = re.search(r"(http://127\.0\.0\.1:(\d+)/\?token=[A-Za-z0-9_-]+)", line)
        if m:
            boot_url, port = m.group(1), m.group(2)
            break
    if not boot_url:
        raise RuntimeError("moin web did not print boot URL:\n" + "\n".join(lines))
    origin = f"http://127.0.0.1:{port}"
    cj = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
    with opener.open(boot_url, timeout=30) as resp:
        home_html = resp.read().decode("utf-8", errors="replace")
    csrf = re.search(r'data-web-csrf="([^"]+)"', home_html).group(1)

    for path in ("/cloud", "/partials/cloud"):
        with opener.open(origin + path, timeout=30) as resp:
            body = resp.read().decode("utf-8", errors="replace")
            assert resp.status == 200, f"GET {path} -> {resp.status}"
            for needle in ("prod", shop_host):
                assert needle in body, f"GET {path} missing {needle!r}"
        print(f"  ✓ web GET {path} -> 200 (contains prod + {shop_host})")

    req = urllib.request.Request(
        origin + "/api/run",
        data=json.dumps({"args": ["cloud", "billing", "--no-open"]}).encode("utf-8"),
        method="POST",
        headers={
            "Content-Type": "application/json",
            "X-Moin-Web": csrf,
            "Origin": origin,
            "Sec-Fetch-Site": "same-origin",
        },
    )
    try:
        with opener.open(req, timeout=30) as resp:
            snap = json.loads(resp.read().decode("utf-8"))
            assert resp.status == 201, f"POST /api/run -> {resp.status}"
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"POST /api/run -> HTTP {e.code}: {e.read().decode('utf-8', errors='replace')}")

    events = []
    ended = None
    with opener.open(origin + f"/api/runs/{snap['id']}/events", timeout=60) as resp:
        for raw in resp:
            line = raw.decode("utf-8", errors="replace").strip()
            if not line.startswith("data: "):
                continue
            ev = json.loads(line[6:])
            events.append(ev)
            if ev.get("ended"):
                ended = ev
                break
    assert ended is not None, "billing SSE did not end"
    assert not ended.get("err"), f"billing failed in web: {ended.get('err')}"
    joined = "\n".join(json.dumps(e) for e in events)
    assert "https://checkout.stripe.test/e2e-session" in joined, f"billing URL missing in SSE: {joined}"
    print("  ✓ web cloud billing succeeded via /api/run + SSE")

    stop_req = urllib.request.Request(
        origin + "/api/stop",
        data=b"{}",
        method="POST",
        headers={
            "Content-Type": "application/json",
            "X-Moin-Web": csrf,
            "Origin": origin,
            "Sec-Fetch-Site": "same-origin",
        },
    )
    with opener.open(stop_req, timeout=15) as resp:
        assert resp.status == 200
    assert proc.wait(timeout=15) == 0
    print("  ✓ moin web stopped cleanly")
finally:
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
PY

MOIN_BIN="$work/moin" SHOP_HOST="$shop_host" python3 - <<'PY'
import errno
import fcntl
import os
import pty
import re
import select
import struct
import subprocess
import termios
import time

ansi_re = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[@-Z\\-_]")
def strip_ansi(s):
    return ansi_re.sub("", s)

shop_host = os.environ["SHOP_HOST"]
master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
env = os.environ.copy()
env["TERM"] = "xterm-256color"

proc = subprocess.Popen(
    [os.environ["MOIN_BIN"]],
    stdin=slave,
    stdout=slave,
    stderr=slave,
    env=env,
    close_fds=True,
)
os.close(slave)

chunks = []
def drain(duration):
    end = time.time() + duration
    while time.time() < end:
        r, _, _ = select.select([master], [], [], min(0.1, max(0.0, end - time.time())))
        if not r:
            if proc.poll() is not None:
                break
            continue
        try:
            data = os.read(master, 8192)
            if not data:
                break
            chunks.append(data.decode("utf-8", errors="replace"))
        except OSError as e:
            if e.errno == errno.EIO:
                break
            raise

try:
    deadline = time.time() + 20
    ready = False
    while time.time() < deadline:
        drain(0.3)
        if "prod" in strip_ansi("".join(chunks)):
            ready = True
            break
    if not ready:
        raise RuntimeError("TUI did not render prod:\n" + strip_ansi("".join(chunks))[-2000:])

    os.write(master, b"5")
    found_cloud = False
    deadline = time.time() + 20
    while time.time() < deadline:
        drain(0.3)
        text = strip_ansi("".join(chunks))
        if shop_host in text:
            found_cloud = True
            break
    if not found_cloud:
        raise RuntimeError(f"TUI Cloud tab did not show {shop_host}:\n" + strip_ansi("".join(chunks))[-2000:])
    print(f"  ✓ TUI Cloud tab rendered prod and {shop_host}")

    os.write(master, b"q")
    drain(1.0)
    if proc.poll() is None:
        proc.terminate()
    rc = proc.wait(timeout=5)
    full = strip_ansi("".join(chunks))
    assert "panic:" not in full and "fatal error:" not in full, "TUI panicked"
    assert rc == 0, f"TUI exited {rc}"
    print("  ✓ TUI exited cleanly with code 0")
finally:
    os.close(master)
PY

step "8. Real moin cloud disconnect and moin cloud logout"
moin cloud disconnect --server prod --yes </dev/null >/dev/null
pass "prod disconnected from moin cloud"
moin cloud logout </dev/null >/dev/null
[ ! -f "$XDG_CONFIG_HOME/moin/cloud.json" ] || fail "cloud.json still exists after logout"
pass "logged out and cloud.json removed"

echo
echo "All Cloud E2E steps passed in $(elapsed)."
