#!/usr/bin/env bash
set -uo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
here=$repo/scripts/e2e

started=$(date +%s)
elapsed() { local s=$(($(date +%s) - started)); printf '%dm%02ds' $((s / 60)) $((s % 60)); }

e2e_work_owned=0
cleanup_e2e_work() {
    if [ "$e2e_work_owned" = 1 ] && [ -n "${E2E_WORK:-}" ]; then
        rm -rf "$E2E_WORK"
    fi
}

if [ -z "${E2E_WORK:-}" ]; then
    E2E_WORK=$(mktemp -d "${TMPDIR:-/tmp}/moin-e2e.XXXXXX")
    export E2E_WORK
    e2e_work_owned=1
    trap cleanup_e2e_work EXIT
    echo "Building moin into $E2E_WORK"
    (cd "$repo" && go build -o "$E2E_WORK/moin" ./cmd/moin) || exit 1
    (cd "$repo" && go build -o "$E2E_WORK/age-keygen" filippo.io/age/cmd/age-keygen) || exit 1
fi

if [ -z "${SERVERS:-}" ]; then
    "$repo/scripts/test-servers.sh" 2 "$here/run.sh" || exit 1
    echo
    echo "All steps passed in $(elapsed)."
    exit 0
fi

work=$E2E_WORK
read -r prod_ip second_ip <<<"$SERVERS"
dashed() { echo "${1//./-}"; }
run=$(date +%j%H%M)
shop=shop-$run
hello=hello-$run
tools=umami-$run
shop_url=https://$shop.$(dashed "$prod_ip").sslip.io
second_shop_url=https://$shop.$(dashed "$second_ip").sslip.io
hello_url=https://$hello.$(dashed "$prod_ip").sslip.io
tools_url=https://$tools.$(dashed "$prod_ip").sslip.io
bucket_secret=e2e-bucket-secret

cat >"$work/ssh_config" <<EOF
Host prod
  HostName $prod_ip
  User root
Host prod-ada
  HostName $prod_ip
  User ada
Host second
  HostName $second_ip
  User root
Host *
  BatchMode yes
  ConnectTimeout 10
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
EOF
mkdir -p "$work/bin"
printf '#!/bin/sh\nexec %s -F %s "$@"\n' "$(command -v ssh)" "$work/ssh_config" >"$work/bin/ssh"
chmod +x "$work/bin/ssh"
export PATH=$work/bin:$PATH
export XDG_CONFIG_HOME=$work/config
exec </dev/null

started=$(date +%s)

pass() { echo "  ✓ $1"; }

fail() {
    echo "  ✗ $1"
    shift
    [ $# -gt 0 ] && printf '%s\n' "$@" | tail -25 | sed 's/^/      /'
    echo "Failed after $(elapsed). Servers: prod $prod_ip, second $second_ip."
    exit 1
}

skip() { echo "  - $1 (skipped: $2)"; }

step() { echo; echo "$* ($(elapsed))"; }

elapsed() { local s=$(($(date +%s) - started)); printf '%dm%02ds' $((s / 60)) $((s % 60)); }

moin() { timeout 900 "$work/moin" "$@"; }

expect() {
    local what=$1 pattern=$2
    shift 2
    if ! out=$("$@" 2>&1); then
        fail "$what" "\`$*\` failed:" "$out"
    fi
    grep -qE -- "$pattern" <<<"$out" || fail "$what" "\`$*\` printed no /$pattern/:" "$out"
    pass "$what"
}

said() {
    grep -qE -- "$2" <<<"$out" || fail "$1" "no /$2/ in:" "$out"
    pass "$1"
}

refuse() {
    local what=$1 pattern=$2 out
    shift 2
    if ! out=$("$@" 2>&1); then
        fail "$what" "\`$*\` failed:" "$out"
    fi
    grep -qE -- "$pattern" <<<"$out" && fail "$what" "\`$*\` printed /$pattern/:" "$out"
    pass "$what"
}

refuse_fail() {
    local what=$1 pattern=$2 out
    shift 2
    if out=$("$@" 2>&1); then
        fail "$what" "\`$*\` succeeded unexpectedly:" "$out"
    fi
    grep -qE -- "$pattern" <<<"$out" && fail "$what" "\`$*\` printed /$pattern/:" "$out"
    pass "$what"
}

eventually() {
    local seconds=$1 what=$2 pattern=$3 out until
    shift 3
    until=$(($(date +%s) + seconds))
    while :; do
        out=$("$@" 2>&1) && grep -qE -- "$pattern" <<<"$out" && break
        [ "$(date +%s)" -ge "$until" ] && fail "$what" "no /$pattern/ after ${seconds}s from \`$*\`:" "$out"
        sleep 5
    done
    pass "$what"
}

get() { curl -sS --max-time 20 "$@"; }

probe_pid=""
second_pid=""

probe_start() {
    local url=$1 log=$2 until
    : >"$log"
    (
        stop=0
        trap 'stop=1' TERM INT
        while [ "$stop" = 0 ]; do
            code=$(curl -sS --max-time 5 -o /dev/null -w '%{http_code}' "$url" 2>/dev/null || echo 000)
            printf '%s\n' "$code" >>"$log"
            sleep 0.05
        done
    ) &
    probe_pid=$!
    until=$(($(date +%s) + 15))
    while [ "$(wc -l <"$log" | tr -d '[:space:]')" -lt 1 ]; do
        if ! kill -0 "$probe_pid" 2>/dev/null; then
            fail "probe exited before recording its first request" "$url"
        fi
        if [ "$(date +%s)" -ge "$until" ]; then
            probe_stop
            fail "probe did not record its first request within 15s" "$url"
        fi
        sleep 0.05
    done
}

probe_stop() {
    if [ -n "${probe_pid:-}" ]; then
        kill "$probe_pid" 2>/dev/null || true
        wait "$probe_pid" 2>/dev/null || true
        probe_pid=""
    fi
}

cleanup_exit() {
    probe_stop
    if [ -n "${second_pid:-}" ]; then
        kill "$second_pid" 2>/dev/null || true
        wait "$second_pid" 2>/dev/null || true
        second_pid=""
    fi
    cleanup_e2e_work
}

trap cleanup_exit EXIT

probe_assert() {
    local what=$1 log=$2 total fails
    probe_stop
    total=$(wc -l <"$log" | tr -d '[:space:]')
    fails=$(grep -cvx '200' "$log" || true)
    [ "${total:-0}" -gt 0 ] || fail "$what" "probe sent 0 requests"
    [ "${fails:-0}" = 0 ] || fail "$what" "$fails of $total requests failed (non-200):" "$(grep -vx '200' "$log" | sort | uniq -c)"
    pass "$what (0/$total failed)"
}

sql() {
    local statement=${*: -1} server=prod
    [ "$1" = --server ] && server=$2
    moin app exec --app "$shop" --server "$server" --service db -- psql -U postgres -tAc "$statement" | tr -d '[:space:]'
}

rows() { sql 'SELECT count(*) FROM visits'; }

marks() { sql "$@" 'SELECT count(*) FROM marks'; }

set_bucket() {
    expect "moin backup set --server $1 --bucket backups" "$1 backs up to backups" sh -c "echo '$bucket_secret' | '$work/moin' backup set --server $1 --endpoint http://$second_ip:8333 --bucket backups --access-key e2e-access"
}

new_key() { "$work/age-keygen" -pq 2>/dev/null | grep '^AGE-SECRET-KEY-PQ-1'; }

public_of() { echo "$1" | "$work/age-keygen" -y; }

in_bucket() { echo "fs.ls /buckets/backups/prod/$shop/postgres-db/backups/" | ssh second docker exec -i bucket weed shell; }

json() { python3 -c "import json, sys; d = json.load(sys.stdin); print($1)"; }

write_yml() {
    local app=$1
    shift
    rm -f moin.yml
    moin init --app "$app" --server prod "$@" --yes >/dev/null || fail "moin init writes moin.yml for $app"
}

new_folder() {
    rm -rf "${work:?}/$1"
    mkdir -p "$work/$1"
    cd "$work/$1" || exit 1
}

first_commit() {
    git init -q -b main && git add . && commit v1
}

git_app() {
    local sample=$1 app=$2
    shift 2
    new_folder "$app"
    cp -r "$here/$sample/." .
    write_yml "$app" "$@"
    first_commit || fail "commit $app"
}

commit() { git -c user.name=ada -c user.email=ada@example.com commit -qam "$1"; }


prepare_second() {
    set -e
    ssh second 'curl -fsSL https://get.docker.com | sh' >/dev/null
    ssh second 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$server_moin"
    ssh second 'mkdir -p /root/s3 && cat > /root/s3/s3.json' <<EOF
{"identities":[{"name":"moin","credentials":[{"accessKey":"e2e-access","secretKey":"$bucket_secret"}],"actions":["Admin","Read","Write","List","Tagging"]}]}
EOF
    ssh second 'docker run -d --name bucket -p 8333:8333 -v /root/s3:/etc/s3 chrislusf/seaweedfs server -s3 -s3.config=/etc/s3/s3.json' >/dev/null
    local i ok=0
    for i in $(seq 40); do
        if ssh second 'echo s3.bucket.create -name backups | docker exec -i bucket weed shell >/dev/null 2>&1; echo s3.bucket.list | docker exec -i bucket weed shell 2>/dev/null' | grep -q backups; then
            ok=1
            break
        fi
        sleep 3
    done
    [ "$ok" = 1 ] || { echo "SeaweedFS bucket backups not ready on second" >&2; exit 1; }
    echo "second is ready"
}

step "Set up: prod $prod_ip, second $second_ip"
arch=$(ssh prod uname -m) || fail "read architecture of prod"
case $arch in
x86_64) arch=amd64 ;;
aarch64) arch=arm64 ;;
esac
server_moin=$work/moin
if [ "linux/$arch" = "$(cd "$repo" && go env GOOS)/$(cd "$repo" && go env GOARCH)" ]; then
    pass "the servers are linux/$arch, like this machine: moin server add installs this moin"
else
    server_moin=$work/moin-linux-$arch
    (cd "$repo" && GOOS=linux GOARCH=$arch go build -o "$server_moin" ./cmd/moin) || fail "build moin for linux/$arch"
    ssh prod 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$server_moin" || fail "copy moin to prod"
    ssh prod 'curl -fsSL https://get.docker.com | sh >/dev/null 2>&1' ||
        fail "put moin on prod by hand"
    pass "the servers are linux/$arch: moin is on prod before moin server add"
fi
prepare_second >"$work/second.log" 2>&1 &
second_pid=$!

step "1. A new server, and a first deploy of $shop, with Postgres, from a fresh git repository"
new_folder empty
out=$(moin app deploy 2>&1) && fail "a folder without moin.yml does not deploy" "$out"
said "a folder without moin.yml does not deploy, and names moin init" "no moin.yml in this folder or below.*moin init"
git_app shop "$shop"
expect "moin init found compose.yml and wrote every line" "^app: $shop server: prod build: compose build_file: compose.yml domains: \\[\\] backups: hourly keep: 7d files: false follow: off $" sh -c "tr '\\n' ' ' <moin.yml"
out=$(moin app deploy 2>&1) && fail "moin app deploy to a server this computer does not know stops" "$out"
said "moin app deploy to a server this computer does not know says how to add it" "server add <user@host>"
out=$(moin server add "root@$prod_ip" 2>&1) && fail "moin server add without a terminal and without --name stops" "$out"
said "a new server gets no name made up: moin asks for --name" "server add root@$prod_ip --name <name>"
expect "moin server add root@$prod_ip --name prod sets up moin" "prod runs moin now|This is prod" moin server add "root@$prod_ip" --name prod --yes
expect "the servers file keeps the name and how to reach it" "^prod root@$prod_ip -$" cat "$XDG_CONFIG_HOME/moin/servers"
expect "moin app deploy deploys $shop" "$shop v[0-9]+ is live: $shop_url" moin app deploy
said "the deploy found Postgres and points at its backups" "Postgres found. No backup yet"
eventually 180 "$shop answers on its instant address, over HTTPS" "shop v1 .*rows=[0-9]+" get "$shop_url/"
expect "$shop wrote a row in Postgres" "^[1-9][0-9]*$" rows

step "2. Everyday work on $shop"
sed -i 's/keep: 7d/keep: 30d/' moin.yml
out=$(moin app deploy 2>&1) && fail "a moin.yml with uncommitted changes does not deploy" "$out"
said "a moin.yml with uncommitted changes does not deploy" "uncommitted changes in moin.yml"
git checkout -q moin.yml
out=$(moin app deploy --app "other-$run" 2>&1) && fail "--app with another name than moin.yml does not deploy" "$out"
said "--app with another name than moin.yml does not deploy" "names app \"$shop\" on server \"prod\""
sed -i 's/"v1"/"v2"/' index.js && commit v2
expect "moin app deploy deploys v2" "$shop v[0-9]+ is live" moin app deploy
eventually 60 "v2 answers" "shop v2" get "$shop_url/"
git clone -q "$work/$shop" "$work/old-$shop" && git -C "$work/old-$shop" reset -q --hard HEAD~1
out=$(cd "$work/old-$shop" && moin app deploy 2>&1) && fail "a folder without the live commit does not deploy: a deploy only moves forward" "$out"
said "it says the folder does not have the live commit, and names --force" "This folder does not have it.*--force"
expect "moin shows prod and $shop" "$shop" moin
expect "moin --json is JSON with $shop" "$shop" sh -c "'$work/moin' --json | python3 -m json.tool"
expect "moin app --json shows $shop on prod" '"prod"' moin app --json
expect "moin app logs --app $shop shows the app's log" "visit /" moin app logs --app "$shop" --server prod --tail 50
expect "moin app exec --app $shop runs a command in the app" "^db$" moin app exec --app "$shop" --server prod -- printenv PGHOST
printf 'GREETING=hello-e2e\n' >"$work/e2e.env"
expect "moin env set --file sets GREETING of $shop" "adds GREETING" moin env set --file "$work/e2e.env" --app "$shop" --server prod --yes
refuse "moin env set --file shows no value" "hello-e2e" moin env set --file "$work/e2e.env" --app "$shop" --server prod --yes
expect "moin env set E2E_ONE takes its value from stdin" "adds E2E_ONE" sh -c "echo e2e-one | '$work/moin' env set E2E_ONE --app '$shop' --server prod"
out=$(moin env rm E2E_ONE --app "$shop" --server prod 2>&1) && fail "moin env rm without a terminal and without --yes stops" "$out"
expect "moin env rm E2E_ONE --yes removes it" "removes E2E_ONE" moin env rm E2E_ONE --app "$shop" --server prod --yes
expect "moin env lists GREETING of $shop" "GREETING" moin env --app "$shop" --server prod
expect "moin env alone lists every app" "$shop" moin env
refuse "moin env shows no value" "hello-e2e" moin env --app "$shop" --server prod
refuse "moin env rm removed E2E_ONE" "E2E_ONE" moin env --app "$shop" --server prod
expect "moin app restart --app $shop --server prod applies the new env" "$shop runs v[0-9]+" moin app restart --app "$shop" --server prod
eventually 60 "$shop runs with the new env" "greeting=hello-e2e" get "$shop_url/"
extra=extra-$run.$(dashed "$prod_ip").sslip.io
write_yml "$shop" --domain "$extra" && commit "add a domain"
expect "a domain in moin.yml goes live with a deploy" "https://$extra" moin app deploy
eventually 120 "$shop answers on its domain, over HTTPS" "shop v2" get "https://$extra/"
expect "moin domain lists it" "$extra" moin domain --app "$shop" --server prod --json
git_app whoami "taker-$run" --domain "$extra"
out=$(moin app deploy 2>&1) && fail "another app cannot take the domain" "$out"
said "another app cannot take the domain" "$extra belongs to $shop already"
cd "$work/$shop" || exit 1
write_yml "$shop" && commit "remove the domain"
expect "a domain taken out of moin.yml goes with a deploy" "$shop v[0-9]+ is live" moin app deploy
refuse "moin domain no longer lists it" "$extra" moin domain --app "$shop" --server prod --json
eventually 30 "the proxy no longer serves it" "^404$" get -k -o /dev/null -w '%{http_code}\n' "https://$extra/"
expect "moin app rollback --app $shop --to v1" "$shop" moin app rollback --app "$shop" --server prod --to v1
eventually 60 "v1 answers again" "shop v1" get "$shop_url/"

step "3. Backups into a bucket on second, restore, undo"
wait "$second_pid" || fail "second could not be set up" "$(cat "$work/second.log")"
second_pid=""
pass "second runs SeaweedFS"
set_bucket prod
refuse "without a terminal it shows no backup key" "AGE-SECRET-KEY" echo "$out"
said "and says how to make one" "backup set --server prod --new-key"
if out=$(moin backup set --server prod --new-key </dev/null 2>&1); then
    fail "moin backup set --new-key without a terminal stops" "it made a key:" "$out"
fi
said "moin backup set --new-key without a terminal stops, and names --public-key" "shown only on a terminal.*--public-key"
key=$(new_key)
[ -n "$key" ] || fail "age-keygen made a backup key"
expect "moin backup set --server prod --public-key gives prod your key" "backup confirm --server prod" sh -c "'$work/moin' backup set --server prod --public-key $(public_of "$key") </dev/null"
expect "moin backup --server prod says whether the bucket is locked" "locked" moin backup --server prod
refuse "moin backup --server prod never shows the secret or your key" "$bucket_secret|AGE-SECRET-KEY" moin backup --server prod --json
expect "moin shows that the key is not confirmed" "your backup key is not confirmed" moin
eventually 240 "the daemon took the first backup by itself" '"id": *"[0-9]{8}T' moin backup --app "$shop" --server prod --json
sql 'CREATE TABLE marks (id serial); INSERT INTO marks DEFAULT VALUES' >/dev/null || fail "write a mark into Postgres"
backup=$(moin backup add --app "$shop" --server prod --json | json 'd[0]["backup"]')
[ -n "$backup" ] || fail "moin backup add --app $shop made a backup" "no backup in its --json"
pass "moin backup add --app $shop made the backup $backup, with 1 mark in Postgres"
sql 'INSERT INTO marks DEFAULT VALUES; INSERT INTO marks DEFAULT VALUES' >/dev/null || fail "insert two more marks into Postgres"
[ "$(marks)" = 3 ] || fail "two more marks after the backup" "$(marks) marks"
pass "two more marks after the backup: 3"
expect "moin backup --app $shop lists the backup" "$backup" moin backup --app "$shop" --server prod
undo=$(moin backup restore --app "$shop" --server prod --to "$backup" --yes --json | json 'd["undo"]') || fail "restore backup $backup"
[ -n "$undo" ] || fail "moin backup restore returned no undo backup"
[ "$(marks)" = 1 ] || fail "moin backup restore --app $shop --to $backup" "$(marks) marks, the backup had 1"
pass "moin backup restore --app $shop --to $backup: 1 mark, as in the backup"
eventually 60 "$shop answers after the restore" "rows=" get "$shop_url/count"
expect "moin backup restore --app $shop --to $undo" "is back at" moin backup restore --app "$shop" --server prod --to "$undo" --yes
[ "$(marks)" = 3 ] || fail "the undo brought the marks back" "$(marks) marks, before the restore there were 3"
pass "the undo brought the marks back: 3"

step "4. Every backup is encrypted, and your key opens it"
expect "the backups lie in the bucket as .age files" "$backup\\.dump\\.age" in_bucket
refuse "and none of them plain" '\.dump$' in_bucket
expect "what lies there is an age file, not a dump" "^age-encryption.org/v1" sh -c "ssh prod moin on-server bucket key send $shop --db postgres-db --backup $backup | head -c 21"
eventually 240 "the daily check restored a backup with the server's key" '"checked_backup"' moin backup --app "$shop" --server prod --json
refuse "the check found nothing wrong" '"check_error"' moin backup --app "$shop" --server prod --json
expect "moin backup confirm --server prod opens a fresh backup here, with your key" "Your key opens backups of prod made with it" sh -c "echo '$key' | '$work/moin' backup confirm --server prod --key-file -"
expect "moin backup --server prod says the key is confirmed" '"confirmed": *true' moin backup --server prod --json
refuse "moin no longer asks for it" "backup key" moin

step "5. An app of the catalog"
new_folder "$tools"
expect "moin init --catalog umami writes compose.yml and moin.yml" "Wrote compose.yml" moin init --catalog umami --dir . --app "$tools" --server prod --yes
mapfile -t secrets < <(grep -oE 'openssl rand .*--server prod' <<<"$out")
[ "${#secrets[@]}" -gt 0 ] || fail "moin init prints how to set the app's secrets" "$out"
for line in "${secrets[@]}"; do
    eval "$line" >/dev/null || fail "set a secret of $tools before its first deploy" "$line"
done
pass "the printed commands set ${#secrets[@]} secrets before the first deploy"
out=$(moin init --catalog umami --dir . --app "$tools" --server prod --yes 2>&1) && fail "moin init --catalog overwrites no compose.yml" "$out"
said "moin init --catalog overwrites no compose.yml" "pass --force to overwrite"
first_commit || fail "commit $tools"
expect "moin app deploy deploys the catalog app" "$tools v[0-9]+ is live" moin app deploy
eventually 180 "umami answers over HTTPS" "<html|<!DOCTYPE" get "$tools_url/"
cd "$work/$shop" || exit 1

step "5b. Local web UI (moin web) and TUI (moin)"
MOIN_BIN="$work/moin" E2E_APP="$tools" python3 - <<'PY' || fail "moin web E2E failed"
import http.cookiejar
import json
import os
import re
import subprocess
import urllib.error
import urllib.request

moin_bin = os.environ["MOIN_BIN"]
app = os.environ["E2E_APP"]
env = os.environ.copy()
env["DISPLAY"] = ""
env["WAYLAND_DISPLAY"] = ""

proc = subprocess.Popen(
    [moin_bin, "web", "--no-open"],
    stdout=subprocess.PIPE,
    stderr=subprocess.STDOUT,
    text=True,
    bufsize=1,
    env=env,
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

    def get(path):
        with opener.open(origin + path, timeout=60) as resp:
            return resp.status, resp.read().decode("utf-8", errors="replace")

    with opener.open(boot_url, timeout=30) as resp:
        home_html = resp.read().decode("utf-8", errors="replace")
    csrf = re.search(r'data-web-csrf="([^"]+)"', home_html).group(1)

    checks = [
        ("/", ["prod", app]),
        ("/servers", ["prod"]),
        ("/servers/prod", ["prod", app]),
        (f"/servers/prod/apps/{app}", ["prod", app]),
        (f"/partials/apps/prod/{app}?tab=overview", [app]),
        (f"/partials/apps/prod/{app}?tab=env", [app]),
        (f"/partials/apps/prod/{app}?tab=domains", [app, "Edit domains in moin.yml"]),
        (f"/partials/apps/prod/{app}?tab=backups", [app]),
        (f"/partials/apps/prod/{app}?tab=deploys", [app]),
        (f"/partials/apps/prod/{app}?tab=settings", [app, "compose.yml"]),
        ("/partials/servers/prod", ["prod"]),
        ("/backups", []),
        ("/catalog", ["umami"]),
        ("/catalog/umami/logo", ["<svg"]),
        ("/cloud", []),
        ("/api/commands", []),
    ]
    for path, needles in checks:
        status, body = get(path)
        assert status == 200, f"GET {path} -> {status}"
        assert body.strip(), f"GET {path} returned empty body"
        for needle in needles:
            assert needle in body, f"GET {path} missing {needle!r}"
    print("  ✓ moin web served all 16 routes and partials")

    def post_json(path, payload):
        req = urllib.request.Request(
            origin + path,
            data=json.dumps(payload).encode("utf-8"),
            method="POST",
            headers={
                "Content-Type": "application/json",
                "X-Moin-Web": csrf,
                "Origin": origin,
                "Sec-Fetch-Site": "same-origin",
            },
        )
        try:
            with opener.open(req, timeout=60) as resp:
                return resp.status, json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            raise RuntimeError(f"POST {path} -> HTTP {e.code}: {e.read().decode('utf-8', errors='replace')}")

    def run_cmd(args, inputs=None, auto_confirm=False):
        payload = {"args": args}
        if inputs is not None:
            payload["inputs"] = inputs
        status, snap = post_json("/api/run", payload)
        assert status == 201, f"POST /api/run {args} -> {status}: {snap}"
        run_id = snap["id"]
        events = []
        last_snap = snap
        answered = False
        with opener.open(origin + f"/api/runs/{run_id}/events", timeout=180) as resp:
            for raw in resp:
                line = raw.decode("utf-8", errors="replace").strip()
                if not line.startswith("data: "):
                    continue
                ev = json.loads(line[6:])
                events.append(ev)
                last_snap = ev
                q = ev.get("question") or ev.get("pending")
                if q and auto_confirm and not answered and q.get("confirm"):
                    qid = ev.get("question_id") or ev.get("pending_id") or ""
                    post_json(f"/api/runs/{run_id}/answer", {"question_id": qid, "yes": True})
                    answered = True
                if ev.get("ended"):
                    break
        assert last_snap.get("ended"), f"SSE stream for {args} did not end"
        return last_snap, events

    def err_of(snap, events):
        if snap.get("err"):
            return snap["err"]
        for ev in reversed(events):
            if ev.get("err"):
                return ev["err"]
        return ""

    snap, evs = run_cmd(["env", "set", "E2E_WEB", "--app", app, "--server", "prod"], inputs=["hello-web"])
    err = err_of(snap, evs)
    assert not err, f"env set failed: {err}"
    _, env_html = get(f"/partials/apps/prod/{app}?tab=env")
    assert "E2E_WEB" in env_html, "env tab missing E2E_WEB"
    assert "hello-web" not in env_html, "env tab leaked secret value"
    print(f"  ✓ moin web env set E2E_WEB ({snap.get('took_ms', '?')}ms, value hidden)")

    snap, evs = run_cmd(
        ["env", "set", "--file", "-", "--app", app, "--server", "prod"],
        inputs=["E2E_BULK_A=bulk-secret-a\nE2E_BULK_B=\"val-b\" # comment\n"],
        auto_confirm=True,
    )
    err = err_of(snap, evs)
    assert not err, f"bulk env set failed: {err}"
    assert "bulk-secret-a" not in json.dumps(evs), "bulk env leaked secret in SSE events"
    _, env_html = get(f"/partials/apps/prod/{app}?tab=env")
    assert "E2E_BULK_A" in env_html and "E2E_BULK_B" in env_html, "env tab missing bulk vars"
    assert "bulk-secret-a" not in env_html, "env tab leaked bulk secret value"
    print(f"  ✓ moin web bulk env set --file - ({snap.get('took_ms', '?')}ms, values hidden)")

    snap, evs = run_cmd(["server", "rm", "--server", "prod"])
    err = err_of(snap, evs)
    joined = err + "\n" + json.dumps(evs)
    assert err and ("still has" in joined or "Remove them first" in joined), f"server rm did not block: {joined}"
    print("  ✓ moin web server rm blocked while apps run")

    status, _ = post_json("/api/stop", {})
    assert status == 200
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

expect "moin env rm E2E_WEB cleans up temporary web test var" "removes E2E_WEB" moin env rm E2E_WEB --app "$tools" --server prod --yes
expect "moin env rm E2E_BULK_A cleans up temporary bulk test var" "removes E2E_BULK_A" moin env rm E2E_BULK_A --app "$tools" --server prod --yes
expect "moin env rm E2E_BULK_B cleans up temporary bulk test var" "removes E2E_BULK_B" moin env rm E2E_BULK_B --app "$tools" --server prod --yes

MOIN_BIN="$work/moin" E2E_APP="$tools" python3 - <<'PY' || fail "moin TUI E2E failed"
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

app = os.environ["E2E_APP"]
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
def read_once(timeout):
    r, _, _ = select.select([master], [], [], max(0.0, timeout))
    if not r:
        return False
    try:
        data = os.read(master, 8192)
        if not data:
            return False
        chunks.append(data.decode("utf-8", errors="replace"))
        return True
    except OSError as e:
        if e.errno == errno.EIO:
            return False
        raise

def wait_for(needles, start_idx=0, timeout=10.0, label=""):
    if isinstance(needles, str):
        needles = (needles,)
    deadline = time.time() + timeout
    while True:
        text = strip_ansi("".join(chunks[start_idx:]))
        if all(n in text for n in needles):
            return
        remaining = deadline - time.time()
        if remaining <= 0 or proc.poll() is not None:
            raise RuntimeError(
                f"TUI did not display {label or needles} within {timeout}s:\n" + text[-2000:]
            )
        read_once(min(0.1, remaining))

try:
    wait_for(("prod", app), timeout=20.0, label=f"prod and {app}")
    print(f"  ✓ moin TUI rendered prod and {app}")

    for seq, expected, label in [
        (b"2", ("Access",), "Servers tab"),
        (b"1", ("Deploys",), "Apps tab"),
        (b"\r", ("←→", "back"), "detail focus"),
        (b"l", ("Set env",), "Env subtab"),
        (b"l", ("domains in moin.yml",), "Domains subtab"),
        (b"?", ("Keys", "esc/q/?"), "help overlay"),
        (b"\x1b", ("←→", "back"), "close help overlay"),
        (b"\x0b", ("Commands", "pick"), "command palette"),
        (b"\x1b", ("←→", "back"), "close command palette"),
        (b"\x1b", ("1-5", "filter"), "back to list"),
    ]:
        if proc.poll() is not None:
            raise RuntimeError(f"TUI exited unexpectedly before {label} (rc={proc.returncode})")
        start_idx = len(chunks)
        os.write(master, seq)
        wait_for(expected, start_idx=start_idx, timeout=10.0, label=label)

    if proc.poll() is None:
        os.write(master, b"q")
    deadline = time.time() + 20.0
    while time.time() < deadline:
        if not read_once(min(0.1, max(0.0, deadline - time.time()))) and proc.poll() is not None:
            break
    rc = proc.wait(timeout=20)
    full = strip_ansi("".join(chunks))
    assert "panic:" not in full and "fatal error:" not in full, "TUI panicked"
    assert rc == 0, f"TUI exited with {rc}"
    print("  ✓ moin TUI handled tabs, overlays, and exited cleanly")
finally:
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
    os.close(master)
PY

step "6. The team: keys, and a sudo user"
ssh-keygen -q -t ed25519 -N '' -C anna@e2e -f "$work/anna"
ssh-keygen -q -t ed25519 -N '' -C bob@e2e -f "$work/bob"
anna() { ssh -i "$work/anna" -o IdentitiesOnly=yes -o IdentityAgent=none prod true; }
fingerprint() { ssh-keygen -lf "$1" | cut -d' ' -f2; }
out=$(moin key add "$work/anna.pub" --server prod 2>&1) && fail "moin key add without --name stops" "$out"
said "it says to name the key" "--name <person>"
expect "moin key add anna.pub --name anna --server prod" "anna may log in to prod" moin key add "$work/anna.pub" --name anna --server prod
out=$(moin key add "$work/bob.pub" --name anna --server prod 2>&1) && fail "a name on a second key stops" "$out"
said "it says the name is taken" "taken"
expect "moin key --server prod lists anna by name" '"name": *"anna"' moin key --server prod --json
expect "moin key without --server lists every server, each by name" '"server": *"prod"' moin key --json
anna || fail "anna logs in with her key"
pass "anna logs in with her key"
expect "moin key rm anna --server prod" "anna can no longer log in" moin key rm anna --server prod --yes
said "it lists what to change" "the bucket's secret key"
anna_out=$(anna 2>&1) && fail "anna is out again" "$anna_out"
grep -qi "Permission denied" <<<"$anna_out" || fail "anna login failed for a reason other than key rejection" "$anna_out"
pass "anna is out again"
cut -d' ' -f1,2 "$work/bob.pub" | ssh prod 'cat >> /root/.ssh/authorized_keys' || fail "append bob key to authorized_keys"
expect "a key without a name shows unknown, with the command that names it" "unknown.*SHA256:" moin key --server prod
said "the command names it" "key rm <fingerprint> --server prod"
out=$(moin key add "$work/bob.pub" --name bob --server prod 2>&1) && fail "moin key add of a key that is there stops" "$out"
said "it says the key is there" "on prod already, as unknown"
expect "moin key rm <fingerprint> takes the unnamed key out" "can no longer log in" moin key rm "$(fingerprint "$work/bob.pub")" --server prod --yes
expect "moin key add bob.pub --name bob adds it again, by name" "bob" moin key add "$work/bob.pub" --name bob --server prod
expect "moin key lists bob by name" '"name": *"bob"' moin key --server prod --json
echo "$(cut -d' ' -f1,2 "$work/anna.pub") bob" | ssh prod 'cat >> /root/.ssh/authorized_keys' || fail "append duplicate bob key to authorized_keys"
out=$(moin key rm bob --server prod --yes 2>&1) && fail "two keys called bob, written by hand: moin key rm bob stops" "$out"
said "it lists both keys and says to take one out by its fingerprint" "ssh-ed25519 SHA256:.*key rm <fingerprint>"
expect "moin key rm <fingerprint> takes anna's key out" "can no longer log in" moin key rm "$(fingerprint "$work/anna.pub")" --server prod --yes
expect "moin key rm bob takes bob out" "bob can no longer log in" moin key rm bob --server prod --yes
ssh prod 'useradd -m -s /bin/bash ada && mkdir -p /home/ada/.ssh && cp /root/.ssh/authorized_keys /home/ada/.ssh/ && chown -R ada: /home/ada/.ssh && echo "ada ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/ada' || fail "create sudo user ada on prod"
git_app hello "$hello" --volume /app/data
ada_moin() { XDG_CONFIG_HOME=$work/config-ada timeout 900 "$work/moin" "$@"; }
expect "ada adds prod as prod-ada: the server tells its name" "This is prod, with" ada_moin server add prod-ada
out=$(ada_moin app deploy 2>&1) && fail "Railpack without a language version in the repo stops" "$out"
said "Railpack without a language version in the repo stops, and names the file to add" "Commit a railpack.json with"
grep -oE '\{"packages".*\}\}' <<<"$out" | head -1 >railpack.json
expect "it shows the lines to add" '"node"' cat railpack.json
git add railpack.json && commit "pin node"
expect "ada, a sudo user, deploys $hello with Railpack" "$hello v[0-9]+ is live" ada_moin app deploy
eventually 120 "hello answers over HTTPS" "hello from a sudo user" get "$hello_url/"
moin app exec --app "$hello" --server prod -- sh -c 'echo kept > /app/data/note' || fail "write into the folder of volumes"
sed -i 's/hello from/hello again from/' index.js && commit v2
expect "a second Railpack deploy goes live" "$hello v[0-9]+ is live" ada_moin app deploy
eventually 60 "the new code answers" "hello again" get "$hello_url/"
expect "the folder in volumes survives the deploy" "^kept$" moin app exec --app "$hello" --server prod -- cat /app/data/note
static=static-$run
new_folder "$static"
echo '<h1>static e2e</h1>' >index.html
write_yml "$static"
expect "moin init writes railpack for a folder with only HTML" "^build: railpack$" cat moin.yml
first_commit || fail "commit $static"
expect "Railpack deploys a static site" "$static v[0-9]+ is live" moin app deploy
eventually 120 "the static site answers over HTTPS" "static e2e" get "https://$static.$(dashed "$prod_ip").sslip.io/"
ssh prod "systemd-run --quiet --unit e2e-queue flock /var/lib/moin/locks/_deploys.lock sleep infinity" || fail "hold the deploy queue on prod"
eventually 10 "another deploy holds the queue" "busy" ssh prod "flock --nonblock /var/lib/moin/locks/_deploys.lock true || echo busy"
moin app deploy >"$work/queued.log" 2>&1 &
queued=$!
eventually 60 "a second deploy waits and names the app before it" "waiting: this server deploys $static first" cat "$work/queued.log"
expect "a restart does not wait for the queue" "." moin app restart --app "$hello" --server prod
ssh prod systemctl stop e2e-queue || fail "free the deploy queue on prod"
wait "$queued" || fail "the waiting deploy goes live" "$(cat "$work/queued.log")"
expect "the waiting deploy goes live" "$static v[0-9]+ is live" cat "$work/queued.log"
refuse_fail "moin server rm prod, the server as a word, never acts" "forgot prod" ada_moin server rm prod
refuse_fail "moin server rm --server prod without a terminal and --yes forgets nothing" "forgot prod" ada_moin server rm --server prod
out=$(ada_moin server rm --server prod --yes 2>&1) && fail "moin server rm --server prod --yes stops when apps still run" "$out"
said "it says apps still run and must be removed first" "still has .* Remove them first"
expect "moin server rm --server prod --force --yes, on ada's computer" "forgot prod" ada_moin server rm --server prod --force --yes

step "7. Images: a fixed version, a rollback"
whoami=whoami-$run
whoami_url=https://$whoami.$(dashed "$prod_ip").sslip.io
new_folder "$whoami"
write_yml "$whoami" --image traefik/whoami:v1.10.2 --build image
first_commit || fail "commit $whoami"
expect "build: image deploys traefik/whoami:v1.10.2" "$whoami v[0-9]+ is live" moin app deploy
eventually 120 "the image answers over HTTPS" "Hostname:" get "$whoami_url/"
image_of() { ssh prod "docker inspect --format '{{index .Config.Labels \"org.opencontainers.image.version\"}}' \$(docker ps -q --filter label=com.docker.compose.project=$1)" | sort | uniq -c | xargs; }
expect "it runs 1.10.2" "1\\.10\\.2" image_of "$whoami"
sed -i 's/v1.10.2/v1.10.3/' moin.yml && commit v1.10.3
expect "a new version in moin.yml goes live" "$whoami v[0-9]+ is live" moin app deploy
expect "it runs 1.10.3" "1\\.10\\.3" image_of "$whoami"
eventually 60 "the new image answers" "Hostname:" get "$whoami_url/"
expect "moin app rollback --app $whoami" "$whoami" moin app rollback --app "$whoami" --server prod
eventually 60 "the old image answers after the rollback" "Hostname:" get "$whoami_url/"
expect "it runs 1.10.2 again" "1\\.10\\.2" image_of "$whoami"

step "Two apps on a private network from moin.yml"
api=netapi-${run}a
caller=netcaller-${run}b
new_folder "$api"
cp "$here/whoami/compose.yml" .
write_yml "$api"
printf 'networks:\n  - e2e-net\n' >>moin.yml
first_commit || fail "commit $api"
expect "$api joins e2e-net with its first deploy" "$api v[0-9]+ is live" moin app deploy
new_folder "$caller"
cat >compose.yml <<EOF
services:
  web:
    build: .
    expose: ["3000"]
    environment:
      API: http://$api/
EOF
cat >Dockerfile <<'EOF'
FROM node:22-alpine
WORKDIR /app
COPY index.js .
CMD ["node", "index.js"]
EOF
cat >index.js <<'EOF'
const http = require("http");
http
  .get(process.env.API, (api) => {
    api.resume();
    http.createServer((req, res) => res.end(`reached the api at startup: ${api.statusCode}\n`)).listen(3000);
  })
  .on("error", (err) => {
    console.error("no api:", err.message);
    process.exit(1);
  });
EOF
write_yml "$caller"
printf 'networks:\n  - e2e-net\n' >>moin.yml
first_commit || fail "commit $caller"
expect "$caller needs $api to start: its very first deploy goes live" "$caller v[0-9]+ is live" moin app deploy
eventually 120 "$caller reached $api while it started" "reached the api at startup: 200" get "https://$caller.$(dashed "$prod_ip").sslip.io/"
expect "$caller started once, without a restart" "^0$" ssh prod "docker inspect -f '{{.RestartCount}}' \$(docker ps -q --filter label=com.docker.compose.project=$caller)"
expect "moin network lists both apps on e2e-net" "^e2e-net $api $caller$" sh -c "'$work/moin' network --server prod --json | python3 -c 'import json, sys; [print(n[\"name\"], *sorted(a[\"app\"] for a in n[\"apps\"])) for n in json.load(sys.stdin)[0][\"networks\"]]'"

step "8. Git and a private registry on second: a branch, version tags, and images from a CI"
registry=registry-$run.$(dashed "$second_ip").sslip.io
reg_user=ada
reg_pass=e2e-registry-password
git_host=git-$run.$(dashed "$second_ip").sslip.io
git_token=e2e-git-token
ssh second "docker run --rm httpd:2 htpasswd -Bbn $reg_user $reg_pass > /root/htpasswd && mkdir -p /root/auth /root/caddy /home/git && mv /root/htpasswd /root/auth/htpasswd && docker network create e2e-registry && docker run -d --name registry --network e2e-registry -p 127.0.0.1:5000:5000 -v /root/auth:/auth -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=e2e -e REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd registry:2" >/dev/null 2>&1 || fail "start a registry with basic auth on second"
git_hash=$(ssh second "docker run --rm caddy:2 caddy hash-password --plaintext $git_token") || fail "hash the git token"
ssh second "cat > /root/caddy/Caddyfile <<'CADDY'
$registry {
	reverse_proxy registry:5000
}
$git_host {
	root * /srv
	basic_auth {
		x-access-token $git_hash
	}
	file_server
}
CADDY
docker run -d --name registry-tls --network e2e-registry -p 80:80 -p 443:443 -v /root/caddy/Caddyfile:/etc/caddy/Caddyfile -v /home/git:/srv:ro caddy:2" >/dev/null 2>&1 || fail "start Caddy for the registry and git"
registry_status() {
    get -o /dev/null -w '%{http_code}\n' "https://$registry/v2/"
    ssh second docker logs --tail 12 registry-tls 2>&1
}
eventually 120 "the registry answers over HTTPS and wants a login" "^401$" registry_status
push_tag() {
    ssh second "echo $reg_pass | docker login localhost:5000 -u $reg_user --password-stdin >/dev/null 2>&1 && docker pull -q traefik/whoami:$2 >/dev/null && docker tag traefik/whoami:$2 localhost:5000/e2e/whoami:$1 && docker push -q localhost:5000/e2e/whoami:$1 >/dev/null && docker image inspect --format '{{index .RepoDigests 0}}' localhost:5000/e2e/whoami:$1 | sed 's/.*@//'"
}
expect "moin registry --server prod is logged in to none" "no registry" moin registry --server prod
expect "moin registry add $registry $reg_user --server prod" "prod pulls from $registry as $reg_user" sh -c "echo '$reg_pass' | '$work/moin' registry add $registry $reg_user --server prod"
expect "moin registry --server prod lists it" "$registry" moin registry --server prod --json
refuse "moin registry never shows the token" "$reg_pass" moin registry --json
git_app=whoami-git-$run
staging=$git_app-staging
repo_url=https://$git_host/e2e.git
push_url=git@$second_ip:e2e.git
update_git_info() { ssh second 'sudo -u git git --git-dir=/home/git/e2e.git update-server-info'; }
ssh second 'useradd -m -s /bin/bash git && mkdir -p /home/git/.ssh && cp /root/.ssh/authorized_keys /home/git/.ssh/ && sudo -u git git init -q --bare -b main /home/git/e2e.git && chown -R git: /home/git/.ssh /home/git/e2e.git' || fail "put a git repo on second"
new_folder "$git_app"
cat >compose.yml <<EOF
services:
  web:
    image: $registry/e2e/whoami:\${MOIN_COMMIT}
    expose: ["80"]
  worker:
    image: $registry/e2e/whoami:\${MOIN_COMMIT}
EOF
write_yml "$git_app" --repo "$repo_url" --branch main
expect "moin init --file adds a staging environment with its own app" "Wrote moin.staging.yml" moin init --file moin.staging.yml --build image --image "$registry/e2e/whoami:\${MOIN_COMMIT}" --repo "$repo_url" --tag 'v*' --yes
expect "staging is an app of its own" "^app: $staging$" cat moin.staging.yml
first_commit || fail "commit $git_app"
git tag v1.0.0 && git remote add origin "$push_url"
out=$(moin app deploy --all 2>&1) && fail "nothing deploys before the commit is pushed" "$out"
said "nothing deploys before the commit is pushed" "2 of 2 apps are not deployed"
git push -q origin main v1.0.0 && update_git_info || fail "push to the repo on second"
push_tag "$(git rev-parse HEAD)" v1.10.2 >/dev/null || fail "the CI pushes the image of the first commit"
out=$(moin app deploy 2>&1) && fail "two apps in one folder: a script has to say which" "$out"
said "two apps in one folder: a script has to say which" "Add --all, or --file"
expect "moin git add $git_host --server prod" "prod can read private repos on $git_host now" sh -c "echo '$git_token' | '$work/moin' git add $git_host --server prod"
apps_count=$(moin app deploy --all --json 2>"$work/all.log" | python3 -c 'import json, sys; print(len(json.load(sys.stdin)))') || fail "moin app deploy --all deploys both" "$(cat "$work/all.log")"
[ "$apps_count" = 2 ] || fail "moin app deploy --all deploys both apps" "$apps_count"
pass "moin app deploy --all deploys both apps with one git token"
git_url=https://$git_app.$(dashed "$prod_ip").sslip.io
eventually 120 "the app from the private registry answers" "Hostname:" get "$git_url/"
expect "web and worker run the image of the first commit" "^2 1\\.10\\.2$" image_of "$git_app"
followed() { moin follow --app "$1" --server prod --json; }
eventually 60 "the server reads the repo with the git token" "\"commit\": *\"$(git rev-parse HEAD)\"" followed "$git_app"
refuse "a key added after the deploy raises no alarm" '"problem"' followed "$git_app"
commit_empty() { git -c user.name=ada -c user.email=ada@example.com commit -q --allow-empty -m "$1"; }
commit_empty v2 && git push -q origin main && update_git_info || fail "push a second commit"
eventually 90 "the server waits for the image of the new commit" "\"waiting\": *\"$registry/e2e/whoami:$(git rev-parse HEAD)\"" followed "$git_app"
expect "the old version keeps running" "^2 1\\.10\\.2$" image_of "$git_app"
push_tag "$(git rev-parse HEAD)" v1.10.3 >/dev/null || fail "the CI pushes the image of the second commit"
eventually 120 "web and worker run the image of the second commit" "^2 1\\.10\\.3$" image_of "$git_app"
expect "staging follows tags and stays at v1.0.0" "^1 1\\.10\\.2$" image_of "$staging"
git tag v2.0.0-rc.1 && git tag v1.1.0 && git push -q origin v2.0.0-rc.1 v1.1.0 && update_git_info || fail "push tags"
eventually 120 "staging deploys v1.1.0, not the prerelease" "^1 1\\.10\\.3$" image_of "$staging"
expect "moin follow names the version" '"version": *"v1\.1\.0"' followed "$staging"
git push -q origin :v1.1.0 && update_git_info || fail "delete the tag"
expect "moin app deploy on a followed app deploys its newest commit again" "$git_app v[0-9]+ is live" moin app deploy --file moin.yml
expect "a deleted tag changes nothing" "^1 1\\.10\\.3$" image_of "$staging"
write_yml "$git_app" && commit "stop following" && git push -q origin main && update_git_info
push_tag "$(git rev-parse HEAD)" v1.10.3 >/dev/null || fail "the CI pushes the image of the last commit"
eventually 120 "follow: off arrives with a push and stops following" "Follows nothing" moin follow --app "$git_app" --server prod
eventually 60 "the app still answers" "Hostname:" get "$git_url/"
expect "moin registry rm $registry --server prod" "prod is logged out of $registry" moin registry rm "$registry" --server prod --yes
ssh second 'docker rm -f registry-tls registry' >/dev/null || fail "stop the registry on second"
cd "$work/$shop" || exit 1

step "9. Alerts on the server itself, to a webhook on prod"
ssh prod 'cat > /root/hook.py && systemd-run --unit e2e-hook python3 /root/hook.py 8098 /root/prod-hooks.log && touch /root/prod-hooks.log' <"$here/hook.py" >/dev/null 2>&1 || fail "start a webhook on prod"
prod_hooks() { ssh prod cat /root/prod-hooks.log; }
expect "moin alert --server prod lists nobody" "Alerts nobody" moin alert --server prod
expect "moin alert add webhook --server prod sends a test alert" "A test alert went out" moin alert add webhook --server prod --url http://127.0.0.1:8098/hook
eventually 30 "the webhook on prod got the test alert" "." prod_hooks
expect "moin alert --server prod lists the webhook" "webhook" moin alert --server prod --json
expect "moin alert rm 1 --server prod" "Removed alert 1" moin alert rm 1 --server prod --yes
refuse "moin alert --server prod lists nothing" "webhook" moin alert --server prod --json
ssh prod 'systemctl stop e2e-hook' || fail "stop e2e-hook on prod"

step "Zero-downtime deploy keeps serving under live HTTP traffic"
zd=zd-$run
zd_url=https://$zd.$(dashed "$prod_ip").sslip.io
new_folder "$zd"
cat >compose.yml <<'EOF'
services:
  web:
    build: .
    expose: ["3000"]
EOF
cat >Dockerfile <<'EOF'
FROM node:22-alpine
WORKDIR /app
COPY index.js .
HEALTHCHECK --interval=1s --timeout=1s --retries=2 CMD wget -qO- http://127.0.0.1:3000/ >/dev/null || exit 1
CMD ["node", "index.js"]
EOF
cat >index.js <<'EOF'
const http = require("http");
const server = http.createServer((req, res) => res.end("zd v1\n"));
server.listen(3000);
process.on("SIGTERM", () => server.close(() => process.exit(0)));
EOF
write_yml "$zd"
first_commit || fail "commit $zd"
expect "initial deploy of $zd v1" "$zd v[0-9]+ is live" moin app deploy
eventually 120 "$zd v1 answers over HTTPS" "zd v1" get "$zd_url/"

sed -i 's/zd v1/zd v2/' index.js && commit v2
probe_start "$zd_url/" "$work/zd-v2.log"
expect "moin app deploy upgrades $zd from v1 to v2" "$zd v[0-9]+ is live" moin app deploy
probe_assert "zero failed requests during v1 -> v2 deploy" "$work/zd-v2.log"
expect "$zd serves v2 right after deploy" "zd v2" get "$zd_url/"

printf 'process.exit(1);\n' >index.js && commit v3-broken
probe_start "$zd_url/" "$work/zd-v3.log"
if out=$(moin app deploy 2>&1); then
    probe_stop
    fail "broken v3 deploy must fail" "$out"
fi
probe_assert "zero failed requests while broken v3 deploy is rejected" "$work/zd-v3.log"
expect "$zd keeps serving v2 after broken v3" "zd v2" get "$zd_url/"

probe_start "$zd_url/" "$work/zd-restart.log"
expect "moin app restart swaps $zd cleanly" "$zd runs v[0-9]+" moin app restart --app "$zd" --server prod
probe_assert "zero failed requests (zero 502s) during moin app restart" "$work/zd-restart.log"
expect "$zd answers HTTP 200 with v2 after restart" "zd v2" get "$zd_url/"

step "App file and volume backups save uploads without touching SQLite"
files=files-$run
files_url=https://$files.$(dashed "$prod_ip").sslip.io
new_folder "$files"
cat >Dockerfile <<'EOF'
FROM node:22-alpine
WORKDIR /app
COPY index.js .
EXPOSE 3000
CMD ["node", "--experimental-sqlite", "index.js"]
EOF
cat >index.js <<'EOF'
const http = require("http");
const fs = require("fs");
const { DatabaseSync } = require("node:sqlite");
fs.mkdirSync("/data", { recursive: true });
const db = new DatabaseSync("/data/app.db");
db.exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, body TEXT)");
if (db.prepare("SELECT count(*) AS n FROM notes").get().n === 0) {
  db.prepare("INSERT INTO notes (body) VALUES (?)").run("before-backup");
}
http.createServer((req, res) => {
  if (req.url === "/add") {
    db.prepare("INSERT INTO notes (body) VALUES (?)").run("after-backup");
  }
  const rows = db.prepare("SELECT body FROM notes ORDER BY id").all().map((r) => r.body).join(",");
  res.end(`notes=${rows}\n`);
}).listen(3000);
EOF
write_yml "$files" --volume /data --backups 15m --keep 30d --files yes
first_commit || fail "commit $files"
expect "deploy $files with SQLite and mounted data folder" "$files v[0-9]+ is live" moin app deploy
eventually 120 "$files answers with initial SQLite row" "notes=before-backup" get "$files_url/"
expect "backups:, keep: and files: in moin.yml set its schedule" "^15m 30d True$" sh -c "'$work/moin' backup --app $files --server prod --json | python3 -c 'import json, sys; s = json.load(sys.stdin)[\"apps\"][0][\"schedule\"]; print(s[\"every\"], s[\"keep\"], s[\"files\"])'"
moin app exec --app "$files" --server prod -- sh -c 'mkdir -p /data/uploads && printf "e2e-upload-payload-2026\n\001\002\003" > /data/uploads/hello.bin' || fail "write uploaded file alongside SQLite"
upload_sha=$(moin app exec --app "$files" --server prod -- sha256sum /data/uploads/hello.bin | awk '{print $1}') || fail "compute sha256 of uploaded file"
[ -n "$upload_sha" ] || fail "compute sha256 of uploaded file"
pass "wrote /data/uploads/hello.bin alongside /data/app.db ($upload_sha)"
files_backup=$(moin backup add --app "$files" --server prod --json | json '[b["backup"] for b in d if b["database"] == "files"][0]') || fail "moin backup add created a files backup"
[ -n "$files_backup" ] || fail "moin backup add created a files backup"
pass "moin backup add backed up files as $files_backup"
expect "add a post-backup row to SQLite" "notes=before-backup,after-backup" get "$files_url/add"
moin app exec --app "$files" --server prod -- rm -f /data/uploads/hello.bin || fail "delete uploaded file on server"
moin app exec --app "$files" --server prod -- test ! -e /data/uploads/hello.bin || fail "uploaded file should be deleted"
pass "deleted /data/uploads/hello.bin on prod"
expect "moin backup restore --db files --yes restores uploaded files" "files of $files is back at $files_backup" moin backup restore --app "$files" --server prod --db files --to "$files_backup" --yes
restored_sha=$(moin app exec --app "$files" --server prod -- sha256sum /data/uploads/hello.bin | awk '{print $1}') || fail "compute sha256 of restored file"
[ "$restored_sha" = "$upload_sha" ] || fail "restored file matches byte-for-byte" "got $restored_sha, want $upload_sha"
pass "uploaded file restored byte-for-byte ($restored_sha)"
eventually 60 "SQLite data (including post-backup row) is completely intact" "notes=before-backup,after-backup" get "$files_url/"

step "Live resource usage with moin stats"
top_json=$(moin stats --server prod --json) || fail "moin stats --server prod --json failed" "$top_json"
SHOP_APP="$shop" python3 <(cat <<'PY'
import json, os, sys
rows = json.load(sys.stdin)
assert isinstance(rows, list) and len(rows) == 1, f"expected 1 server entry, got {rows}"
s = rows[0]
assert s.get("server") == "prod", f"unexpected server: {s}"
assert not s.get("error"), f"top error: {s}"
assert s.get("cpus", 0) > 0 and s.get("cpu", 0) > 0, f"expected cpus>0 and cpu>0: {s}"
assert s.get("mem_used", 0) > 0 and s.get("mem_total", 0) > 0 and s.get("mem_percent", 0) > 0, f"expected memory>0: {s}"
assert s.get("disk_used", 0) > 0 and s.get("disk_total", 0) > 0 and s.get("disk_percent", 0) > 0, f"expected disk>0: {s}"
apps = s.get("apps") or []
shop = [a for a in apps if a.get("name") == os.environ["SHOP_APP"]]
assert shop and shop[0].get("containers", 0) >= 1, f"running shop entry missing in apps: {apps}"
print(f"  ✓ moin stats: cpu={s['cpu']}% mem={s['mem_percent']}% disk={s['disk_percent']}% apps={len(apps)}")
PY
) <<<"$top_json" || fail "moin stats --json validation failed" "$top_json"

step "Audit trail with moin history never leaks secrets"
expect "set distinctive secret E2E_SECRET_TOKEN" "adds E2E_SECRET_TOKEN" sh -c "echo 'SUPER_SECRET_E2E_42' | '$work/moin' env set E2E_SECRET_TOKEN --app '$shop' --server prod"
hist_json=$(moin history --server prod --limit 200 --json) || fail "moin history --server prod --json failed" "$hist_json"
python3 <(cat <<'PY'
import json, sys
raw = sys.stdin.read()
assert "SUPER_SECRET_E2E_42" not in raw, "SECRET LEAKED in moin history --json!"
entries = json.loads(raw)
assert isinstance(entries, list) and len(entries) > 0, "history is empty"
actions = {e.get("action") for e in entries}
assert "deploy" in actions, f"deploy missing from history actions: {actions}"
assert any(e.get("action") == "env set" and e.get("detail") == "E2E_SECRET_TOKEN" for e in entries), "env set E2E_SECRET_TOKEN missing from history"
print(f"  ✓ moin history recorded deploy and env set ({len(entries)} entries, zero secret leaks)")
PY
) <<<"$hist_json" || fail "moin history --json validation failed" "$hist_json"
expect "clean up E2E_SECRET_TOKEN" "removes E2E_SECRET_TOKEN" moin env rm E2E_SECRET_TOKEN --app "$shop" --server prod --yes

step "Monorepo subfolder follow only deploys when its folder changes"
ssh prod 'command -v git >/dev/null || (apt-get update -qq && apt-get install -y -qq git >/dev/null)' || fail "ensure git is installed on prod"
ssh prod 'rm -rf /root/e2e-mono.git && git init -q --bare /root/e2e-mono.git && git --git-dir=/root/e2e-mono.git symbolic-ref HEAD refs/heads/main' || fail "create bare monorepo on prod"
mono=mono-$run
mono_url=https://$mono.$(dashed "$prod_ip").sslip.io
new_folder "$mono"
mkdir -p apps/web apps/other
cat >"apps/web/compose.yml" <<'EOF'
services:
  web:
    build: .
    expose: ["3000"]
EOF
cat >"apps/web/Dockerfile" <<'EOF'
FROM node:22-alpine
WORKDIR /app
COPY index.js .
CMD ["node", "index.js"]
EOF
cat >"apps/web/index.js" <<'EOF'
require("http").createServer((req, res) => res.end("mono v1\n")).listen(3000);
EOF
printf 'other v1\n' >"apps/other/README.txt"
mono_repo=https://$git_host/e2e-mono.git
ssh second 'sudo -u git git init -q --bare -b main /home/git/e2e-mono.git && chown -R git: /home/git/e2e-mono.git' || fail "put the monorepo on second"
update_mono_info() { ssh second 'sudo -u git git --git-dir=/home/git/e2e-mono.git update-server-info'; }
cd apps/web || exit 1
write_yml "$mono" --repo "$mono_repo" --branch main
cd ../.. || exit 1
first_commit || fail "commit the monorepo"
git remote add origin git@$second_ip:e2e-mono.git
git push -q -u origin main && update_mono_info || fail "push initial monorepo commit"

cd apps/web || exit 1
expect "the first deploy of $mono, from apps/web, follows main" "$mono v[0-9]+ is live" moin app deploy
eventually 120 "$mono answers mono v1" "mono v1" get "$mono_url/"
expect "moin follow shows the branch and the folder" "the branch main of $mono_repo \(folder apps/web\)" moin follow --app "$mono" --server prod
c1=$(git -C "$work/$mono" rev-parse HEAD)
eventually 180 "daemon processed initial monorepo commit $c1" "\"commit\": *\"$c1\"" ssh prod "cat /var/lib/moin/apps/$mono/app.json"
deploys_before=$(moin app history --app "$mono" --server prod --json | json 'len(d[0]["deploys"])') || fail "read deploy count of $mono"

printf 'other v2\n' >>"$work/$mono/apps/other/README.txt"
git -C "$work/$mono" -c user.name=ada -c user.email=ada@example.com commit -qam "touch apps/other only"
c2=$(git -C "$work/$mono" rev-parse HEAD)
git -C "$work/$mono" push -q origin main && update_mono_info || fail "push apps/other commit"
eventually 180 "daemon inspected apps/other-only commit $c2" "\"commit\": *\"$c2\"" ssh prod "cat /var/lib/moin/apps/$mono/app.json"
deploys_after_other=$(moin app history --app "$mono" --server prod --json | json 'len(d[0]["deploys"])') || fail "read deploy count after apps/other commit"
[ "$deploys_after_other" = "$deploys_before" ] || fail "apps/other commit must not trigger a deploy" "deploys changed from $deploys_before to $deploys_after_other"
pass "apps/other-only commit kept deploy count unchanged ($deploys_after_other)"

sed -i 's/mono v1/mono v2/' "$work/$mono/apps/web/index.js"
git -C "$work/$mono" -c user.name=ada -c user.email=ada@example.com commit -qam "update apps/web to v2"
git -C "$work/$mono" push -q origin main && update_mono_info || fail "push apps/web commit"
eventually 180 "apps/web commit deployed mono v2 live" "mono v2" get "$mono_url/"
deploys_after_web=$(moin app history --app "$mono" --server prod --json | json 'len(d[0]["deploys"])') || fail "read deploy count after apps/web commit"
[ "$deploys_after_web" -gt "$deploys_before" ] || fail "deploy count should increase after apps/web change" "still $deploys_after_web"
pass "apps/web commit triggered deploy ($deploys_before -> $deploys_after_web)"
write_yml "$mono" && commit "stop following"
expect "follow: off in a new commit stops it with a deploy by hand" "$mono v[0-9]+ is live" moin app deploy
expect "$mono follows nothing" "Follows nothing" moin follow --app "$mono" --server prod
ssh prod "sed -i '/e2e-mono-key/d' /root/.ssh/authorized_keys && rm -rf /root/e2e-mono.git" || fail "clean up monorepo on prod"

step "10. prod is gone: its backup on another server, with only your key"
cd "$work/$shop" || exit 1
ssh prod 'systemctl stop moin-daemon && rm /etc/moin/backup.key' || fail "remove prod backup key"
pass "prod's key is gone: only yours opens its backups now"
expect "moin server add second --name second starts its daemon" "This is second" moin server add second --name second --yes
sed -i "s/^server: prod$/server: second/" moin.yml && commit "move to second"
expect "server: second in moin.yml puts $shop on a server that never had it" "$shop v[0-9]+ is live" moin app deploy
set_bucket second
other=$(new_key)
expect "moin backup set --server second --public-key gives second another key" "backup confirm --server second" sh -c "'$work/moin' backup set --server second --public-key $(public_of "$other") </dev/null"
expect "moin backup --app $shop --server second --from prod lists prod's backups" "$backup" moin backup --app "$shop" --server second --from prod
eventually 60 "$shop on second starts without prod's data" "^t$" sql --server second "SELECT to_regclass('public.marks') IS NULL"
if out=$(moin backup restore --app "$shop" --server second --from prod --to "$backup" --yes </dev/null 2>&1); then
    fail "second cannot open prod's backup by itself" "the restore worked without your key:" "$out"
fi
said "second cannot open prod's backup by itself, and says how" "Open it with your backup key: .?moin backup restore --app $shop --server second --from prod --to $backup --key-file"
if out=$(echo "$other" | moin backup restore --app "$shop" --server second --from prod --to "$backup" --key-file - --yes 2>&1); then
    fail "another backup key opens nothing" "the restore worked with the key of second:" "$out"
fi
eventually 60 "a restore that could not open the backup changed nothing" "^t$" sql --server second "SELECT to_regclass('public.marks') IS NULL"
eventually 60 "another key opens nothing, nothing changed and $shop still runs" "^[0-9]+$" sql --server second 'SELECT count(*) FROM visits'
expect "moin backup restore --app $shop --server second --from prod --to $backup --key-file -, with your key" "is back at $backup" sh -c "echo '$key' | '$work/moin' backup restore --app $shop --server second --from prod --to $backup --key-file - --yes"
[ "$(marks --server second)" = 1 ] || fail "second has the data of prod's backup" "$(marks --server second) marks, the backup had 1"
pass "second has the data of prod's backup: 1 mark"
eventually 60 "$shop answers on second with them" "rows=" get "$second_shop_url/count"

echo
echo "Steps 1-10 passed in $(elapsed)."
