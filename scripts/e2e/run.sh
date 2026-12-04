#!/usr/bin/env bash
# The whole product on two real servers, in one command:
#
#   scripts/e2e/run.sh
#
# It builds moin, rents two servers with scripts/test-servers.sh and
# deletes them at the end, also when a step fails:
#
#   prod     the server you deploy to
#   second   the bucket (SeaweedFS), the watcher and a webhook for alerts,
#            and at the end the server prod's copy is restored to
#
# Each step prints ✓ or ✗ with the reason. The first ✗ ends the run.
# Your ~/.ssh/config and ~/.config/moin stay as they are: ssh reads a
# config of this run, and moin a config folder of this run.
set -uo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
here=$repo/scripts/e2e

# ---------------------------------------------------------------- set up

# Without servers yet: build moin, rent two servers and run again on them.
if [ -z "${SERVERS:-}" ]; then
    E2E_WORK=$(mktemp -d "${TMPDIR:-/tmp}/moin-e2e.XXXXXX")
    export E2E_WORK
    echo "Building moin into $E2E_WORK"
    (cd "$repo" && go build -o "$E2E_WORK/moin" ./cmd/moin) || exit 1
    # A script never sees a new backup key: it makes its own with age.
    (cd "$repo" && go build -o "$E2E_WORK/age-keygen" filippo.io/age/cmd/age-keygen) || exit 1
    exec "$repo/scripts/test-servers.sh" 2 "$here/run.sh"
fi

work=$E2E_WORK
read -r prod_ip second_ip <<<"$SERVERS"
dashed() { echo "${1//./-}"; }
# Every run names its apps anew. Let's Encrypt gives one name five
# certificates a week, and Hetzner hands out the same addresses again.
run=$(date +%j%H%M)
shop=shop-$run
hello=hello-$run
tools=it-tools-$run
shop_url=https://$shop.$(dashed "$prod_ip").sslip.io
second_shop_url=https://$shop.$(dashed "$second_ip").sslip.io
hello_url=https://$hello.$(dashed "$prod_ip").sslip.io
tools_url=https://$tools.$(dashed "$prod_ip").sslip.io
watcher_url=https://watcher-$run.$(dashed "$second_ip").sslip.io
watcher_password=e2e-watcher-password
bucket_secret=e2e-bucket-secret

# ssh prod, ssh prod-ada and ssh second, for moin and for this script.
# moin adds prod as root@<its IP>, and second by its alias.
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
# No command may wait for a terminal, unless the step gives it one.
exec </dev/null

started=$(date +%s)

# ---------------------------------------------------------------- helpers

pass() { echo "  ✓ $1"; }

# fail says what went wrong and ends the run; test-servers.sh then deletes
# the servers.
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

# moin is the CLI of this run. No call may hang the run.
moin() { timeout 900 "$work/moin" "$@"; }

# expect <what> <pattern> <command…>: the command works and prints the
# pattern (grep -E).
expect() {
    local what=$1 pattern=$2
    shift 2
    if ! out=$("$@" 2>&1); then
        fail "$what" "\`$*\` failed:" "$out"
    fi
    grep -qE -- "$pattern" <<<"$out" || fail "$what" "\`$*\` printed no /$pattern/:" "$out"
    pass "$what"
}

# said <what> <pattern>: the command of the last expect printed the
# pattern too.
said() {
    grep -qE -- "$2" <<<"$out" || fail "$1" "no /$2/ in:" "$out"
    pass "$1"
}

# refuse <what> <pattern> <command…>: the command prints nothing like the
# pattern.
refuse() {
    local what=$1 pattern=$2 out
    shift 2
    out=$("$@" 2>&1)
    grep -qE -- "$pattern" <<<"$out" && fail "$what" "\`$*\` printed /$pattern/:" "$out"
    pass "$what"
}

# eventually <seconds> <what> <pattern> <command…>: the command prints the
# pattern within that time; it is tried every 5 seconds.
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

# get is a page over HTTPS, with a certificate that must be valid.
get() { curl -sS --max-time 20 "$@"; }

# sql [--server server] <statement> runs SQL in shop's Postgres, on prod
# when no server is named, with moin exec.
sql() {
    local statement=${*: -1} server=prod
    [ "$1" = --server ] && server=$2
    moin exec --app "$shop" --server "$server" --service db -- psql -U postgres -tAc "$statement" | tr -d '[:space:]'
}

# rows is how many rows the table visits of shop has: the app writes one
# for each request, also for those of strangers on the internet.
rows() { sql 'SELECT count(*) FROM visits'; }

# marks [--server server] is how many rows the table marks has, which only this
# run writes: what a restore is measured by.
marks() { sql "$@" 'SELECT count(*) FROM marks'; }

# set_bucket <server> gives the server the bucket on second. Without a
# terminal moin shows no new backup key: out says how to make one.
set_bucket() {
    expect "moin backups set --server $1 --bucket backups" "$1 backs up to backups" sh -c "echo '$bucket_secret' | '$work/moin' backups set --server $1 --endpoint http://$second_ip:8333 --bucket backups --access-key e2e-access"
}

# new_key prints a new backup key, made with age as a script would.
new_key() { "$work/age-keygen" -pq 2>/dev/null | grep '^AGE-SECRET-KEY-PQ-1'; }

# public_of <key> prints the public half of a backup key.
public_of() { echo "$1" | "$work/age-keygen" -y; }

# in_bucket lists the files of prod's shop as they lie in the bucket.
in_bucket() { echo "fs.ls /buckets/backups/prod/$shop/postgres-db/copies/" | ssh second docker exec -i bucket weed shell; }

# json <python expression> reads JSON on stdin and prints the expression
# of it, d being the JSON.
json() { python3 -c "import json, sys; d = json.load(sys.stdin); print($1)"; }

# git_app <test app> <name> makes a fresh git repository of a test app in
# the work folder. The folder's name is the app's name.
git_app() {
    rm -rf "${work:?}/$2"
    cp -r "$here/$1" "$work/$2"
    git -C "$work/$2" init -q
    git -C "$work/$2" add .
    git -C "$work/$2" -c user.name=ada -c user.email=ada@example.com commit -qm v1
}

commit() { git -c user.name=ada -c user.email=ada@example.com commit -qam "$1"; }

# hooks are the alerts the webhook on second got.
hooks() { ssh second cat /root/hooks.log; }

# ---------------------------------------------------------------- second

# prepare_second sets up the second server: Docker, moin, SeaweedFS as the
# bucket, a webhook, and Caddy, which gives the watcher HTTPS. It runs in
# the background while prod deploys.
prepare_second() {
    set -e
    ssh second 'curl -fsSL https://get.docker.com | sh' >/dev/null
    ssh second 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$server_moin"
    ssh second 'mkdir -p /root/s3 && cat > /root/s3/s3.json' <<EOF
{"identities":[{"name":"moin","credentials":[{"accessKey":"e2e-access","secretKey":"$bucket_secret"}],"actions":["Admin","Read","Write","List","Tagging"]}]}
EOF
    ssh second 'docker run -d --name bucket -p 8333:8333 -v /root/s3:/etc/s3 chrislusf/seaweedfs server -s3 -s3.config=/etc/s3/s3.json' >/dev/null
    local i
    for i in $(seq 40); do
        ssh second 'echo s3.bucket.create -name backups | docker exec -i bucket weed shell >/dev/null 2>&1; echo s3.bucket.list | docker exec -i bucket weed shell 2>/dev/null' | grep -q backups && break
        sleep 3
    done
    ssh second 'cat > /root/hook.py && systemd-run --unit e2e-hook python3 /root/hook.py 8099 /root/hooks.log && touch /root/hooks.log' <"$here/hook.py" >/dev/null 2>&1
    ssh second "docker run -d --name proxy --network host caddy:2 caddy reverse-proxy --from ${watcher_url#https://} --to 127.0.0.1:8080" >/dev/null
    echo "second is ready"
}

# ---------------------------------------------------------------- the run

step "Set up: prod $prod_ip, second $second_ip"
arch=$(ssh prod uname -m)
case $arch in
x86_64) arch=amd64 ;;
aarch64) arch=arm64 ;;
esac
server_moin=$work/moin
if [ "linux/$arch" = "$(cd "$repo" && go env GOOS)/$(cd "$repo" && go env GOARCH)" ]; then
    pass "the servers are linux/$arch, like this machine: moin servers add installs this moin"
else
    # A dev build installs only itself, so a server of another kind gets
    # its build before moin servers add, which then starts its daemon.
    server_moin=$work/moin-linux-$arch
    (cd "$repo" && GOOS=linux GOARCH=$arch go build -o "$server_moin" ./cmd/moin) || fail "build moin for linux/$arch"
    ssh prod 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$server_moin"
    ssh prod 'curl -fsSL https://get.docker.com | sh >/dev/null 2>&1' ||
        fail "put moin on prod by hand"
    pass "the servers are linux/$arch: moin is on prod before moin servers add"
fi
prepare_second >"$work/second.log" 2>&1 &
second_pid=$!

step "1. A new server, and a first deploy of $shop, with Postgres, from a fresh git repository"
git_app shop "$shop"
cd "$work/$shop" || exit 1
out=$(moin deploy --app "$shop" --server prod 2>&1) && fail "moin deploy to a server this laptop does not know stops" "$out"
said "moin deploy to a server this laptop does not know says how to add it" "servers add <user@host>"
out=$(moin servers add "root@$prod_ip" 2>&1) && fail "moin servers add without a terminal and without --name stops" "$out"
said "a new server gets no name made up: moin asks for --name" "servers add root@$prod_ip --name <name>"
expect "moin servers add root@$prod_ip --name prod sets up moin" "prod runs moin now|This is prod" moin servers add "root@$prod_ip" --name prod --yes
expect "the servers file keeps the name and how to reach it" "^prod root@$prod_ip -$" cat "$XDG_CONFIG_HOME/moin/servers"
expect "moin deploy --app $shop --server prod deploys" "$shop v[0-9]+ is live: $shop_url" moin deploy --app "$shop" --server prod
said "the deploy found Postgres and points at its backups" "Postgres found. No backup yet"
eventually 180 "$shop answers on its instant address, over HTTPS" "shop v1 .*rows=[0-9]+" get "$shop_url/"
expect "$shop wrote a row in Postgres" "^[1-9][0-9]*$" rows

step "2. Everyday work on $shop"
sed -i 's/"v1"/"v2"/' index.js && commit v2
out=$(moin deploy --app "$shop" 2>&1) && fail "moin deploy without --server stops: moin never picks a server" "$out"
said "it prints the command to type, and where $shop runs" "moin deploy --app $shop --server <server>.*$shop runs on prod"
out=$(moin logs "$shop" 2>&1) && fail "the app as a word stops: it never acts" "$out"
said "it prints the new form" "The app is a flag. Type: .?moin logs --app <app> --server <server>"
expect "moin deploy --app $shop --server prod deploys v2" "$shop v[0-9]+ is live" moin deploy --app "$shop" --server prod
eventually 60 "v2 answers" "shop v2" get "$shop_url/"
git clone -q "$work/$shop" "$work/old-$shop" && git -C "$work/old-$shop" reset -q --hard HEAD~1
out=$(cd "$work/old-$shop" && moin deploy --app "$shop" --server prod 2>&1) && fail "a folder without the live commit does not deploy: a deploy only moves forward" "$out"
said "it says the folder does not have the live commit, and names --force" "This folder does not have it.*--force"
expect "moin shows prod and $shop" "$shop" moin
expect "moin --json is JSON with $shop" "$shop" sh -c "'$work/moin' --json | python3 -m json.tool"
expect "moin apps --json shows $shop on prod" '"prod"' moin apps --json
expect "moin logs --app $shop shows the app's log" "visit /" moin logs --app "$shop" --server prod --tail 50
expect "moin exec --app $shop runs a command in the app" "^db$" moin exec --app "$shop" --server prod -- printenv PGHOST
printf 'GREETING=hello-e2e\n' >"$work/e2e.env"
expect "moin env set --file sets GREETING of $shop" "adds GREETING" moin env set --file "$work/e2e.env" --app "$shop" --server prod --yes
refuse "moin env set --file shows no value" "hello-e2e" moin env set --file "$work/e2e.env" --app "$shop" --server prod --yes
expect "moin env set E2E_ONE takes its value from stdin" "adds E2E_ONE" sh -c "echo e2e-one | '$work/moin' env set E2E_ONE --app '$shop' --server prod"
out=$(moin env rm E2E_ONE --app "$shop" --server prod 2>&1) && fail "moin env rm without a terminal and without --yes stops" "$out"
expect "moin env rm E2E_ONE --yes removes it" "removes E2E_ONE" moin env rm E2E_ONE --app "$shop" --server prod --yes
out=$(moin env edit --app "$shop" --server prod 2>&1) && fail "moin env edit is gone" "$out"
said "it prints the new form" "env set --file <file\|-> --app <app> --server <server>"
expect "moin env lists GREETING of $shop" "GREETING" moin env --app "$shop" --server prod
expect "moin env alone lists every app" "$shop" moin env
refuse "moin env shows no value" "hello-e2e" moin env --app "$shop" --server prod
refuse "moin env rm removed E2E_ONE" "E2E_ONE" moin env --app "$shop" --server prod
eventually 60 "$shop runs with the new env" "greeting=hello-e2e" get "$shop_url/"
expect "moin domains add shop.example.com --app $shop" "shop.example.com" moin domains add shop.example.com --app "$shop" --server prod
expect "moin domains lists it" "shop.example.com" moin domains --json
expect "moin domains rm shop.example.com --app $shop" "no longer answers on shop.example.com" moin domains rm shop.example.com --app "$shop" --server prod --yes
refuse "the domain is gone" "shop.example.com" moin domains --app "$shop" --server prod --json
expect "moin rollback --app $shop --to v1" "$shop" moin rollback --app "$shop" --server prod --to v1
eventually 60 "v1 answers again" "shop v1" get "$shop_url/"

step "3. Backups into a bucket on second, restore, undo"
wait "$second_pid" || fail "second could not be set up" "$(cat "$work/second.log")"
pass "second runs SeaweedFS, a webhook and Caddy"
set_bucket prod
refuse "without a terminal it shows no backup key" "AGE-SECRET-KEY" echo "$out"
said "and says how to make one" "backups set --server prod --new-key"
if out=$(moin backups set --server prod --new-key </dev/null 2>&1); then
    fail "moin backups set --new-key without a terminal stops" "it made a key:" "$out"
fi
said "moin backups set --new-key without a terminal stops, and names --public-key" "shown only on a terminal.*--public-key"
key=$(new_key)
[ -n "$key" ] || fail "age-keygen made a backup key"
expect "moin backups set --server prod --public-key gives prod your key" "backups confirm --server prod" sh -c "'$work/moin' backups set --server prod --public-key $(public_of "$key") </dev/null"
expect "moin backups --server prod says whether the bucket is locked" "locked" moin backups --server prod
refuse "moin backups --server prod never shows the secret or your key" "$bucket_secret|AGE-SECRET-KEY" moin backups --server prod --json
expect "moin shows that the key is not confirmed" "your backup key is not confirmed" moin
eventually 240 "the daemon took the first copy by itself" '"copies"' moin backups --app "$shop" --server prod --json
sql 'CREATE TABLE marks (id serial); INSERT INTO marks DEFAULT VALUES' >/dev/null || fail "write a mark into Postgres"
copy=$(moin backups add --app "$shop" --server prod --json | json 'd[0]["copy"]')
[ -n "$copy" ] || fail "moin backups add --app $shop made a copy" "no copy in its --json"
pass "moin backups add --app $shop made the copy $copy, with 1 mark in Postgres"
sql 'INSERT INTO marks DEFAULT VALUES; INSERT INTO marks DEFAULT VALUES' >/dev/null
[ "$(marks)" = 3 ] || fail "two more marks after the copy" "$(marks) marks"
pass "two more marks after the copy: 3"
expect "moin backups --app $shop lists the copy" "$copy" moin backups --app "$shop" --server prod
undo=$(moin backups restore --app "$shop" --server prod --to "$copy" --yes --json | json 'd["undo"]')
[ "$(marks)" = 1 ] || fail "moin backups restore --app $shop --to $copy" "$(marks) marks, the copy had 1"
pass "moin backups restore --app $shop --to $copy: 1 mark, as in the copy"
eventually 60 "$shop answers after the restore" "rows=" get "$shop_url/count"
expect "moin backups restore --app $shop --to $undo" "is back at" moin backups restore --app "$shop" --server prod --to "$undo" --yes
[ "$(marks)" = 3 ] || fail "the undo brought the marks back" "$(marks) marks, before the restore there were 3"
pass "the undo brought the marks back: 3"

step "4. Every copy is encrypted, and your key opens it"
expect "the copies lie in the bucket as .age files" "$copy\\.dump\\.age" in_bucket
refuse "and none of them plain" '\.dump$' in_bucket
expect "what lies there is an age file, not a dump" "^age-encryption.org/v1" sh -c "ssh prod moin here bucket key send $shop --db postgres-db --copy $copy | head -c 21"
eventually 240 "the daily check restored a copy with the server's key" '"checked_copy"' moin backups --app "$shop" --server prod --json
refuse "the check found nothing wrong" '"check_error"' moin backups --app "$shop" --server prod --json
expect "moin backups confirm --server prod opens a fresh copy here, with your key" "Your key opens the copies of prod" sh -c "echo '$key' | '$work/moin' backups confirm --server prod --key-file -"
expect "moin backups --server prod says the key is confirmed" '"confirmed": *true' moin backups --server prod --json
refuse "moin no longer asks for it" "backup key" moin

step "5. A watcher on second"
ssh second "mkdir -p /etc/moin && umask 077 && cat > /etc/moin/watcher.yml" <<EOF
password: $watcher_password
alerts:
  - kind: webhook
    url: http://127.0.0.1:8099/hook
EOF
ssh second 'cat > /etc/systemd/system/moin-watcher.service && systemctl daemon-reload && systemctl start moin-watcher' <<'EOF'
[Service]
ExecStart=/usr/local/bin/moin watcher run --listen 127.0.0.1:8080
Restart=always
EOF
eventually 120 "moin watcher run answers over HTTPS with its sign-in page" "password" get -L "$watcher_url/"
expect "the watcher signs in with its password" "" get -o /dev/null -c "$work/watcher.cookies" -d "password=$watcher_password" "$watcher_url/login"
grep -q moin-watcher "$work/watcher.cookies" || fail "the watcher sets its cookie on sign-in"
line=$(ssh second moin watcher token --server prod --url "$watcher_url" | grep 'watcher connect .* --server prod')
# The line is: moin watcher connect <url> <token> --server prod
token=$(printf '%s' "$line" | awk '{print $5}')
[ -n "$token" ] || fail "moin watcher token --server prod prints the connect line" "$line"
pass "moin watcher token --server prod prints: ${line/$token/<token>}"
ssh second "printf 'servers:\n  prod: %s\n' $token >> /etc/moin/watcher.yml && systemctl restart moin-watcher"
expect "moin watcher connect --server prod" "prod reports to $watcher_url" moin watcher connect "$watcher_url" "$token" --server prod
expect "moin servers shows the watcher" "${watcher_url#https://}" moin servers
expect "moin watcher lists the watcher prod reports to" "${watcher_url#https://}" moin watcher
expect "moin watcher --json lists it" "$watcher_url" moin watcher --json
eventually 150 "a report arrived: the page shows prod and $shop" "$shop" get -b "$work/watcher.cookies" "$watcher_url/"
ssh second 'truncate -s 0 /root/hooks.log'
ssh prod systemctl stop moin-daemon
pass "prod's daemon stopped"
eventually 330 "the watcher alerted the silence to the webhook" "prod stopped reporting" hooks
ssh prod systemctl start moin-daemon
eventually 150 "and that prod reports again" "prod reports again" hooks

step "6. An app of the catalog"
cd "$work" || exit 1
expect "moin deploy --app $tools --server prod --catalog it-tools" "$tools v[0-9]+ is live" moin deploy --app "$tools" --server prod --catalog it-tools
eventually 120 "it-tools answers over HTTPS" "<html|<!DOCTYPE" get "$tools_url/"
cd "$work/$shop" || exit 1

step "7. The team: keys, and a sudo user"
ssh-keygen -q -t ed25519 -N '' -C anna@e2e -f "$work/anna"
ssh-keygen -q -t ed25519 -N '' -C bob@e2e -f "$work/bob"
anna() { ssh -i "$work/anna" -o IdentitiesOnly=yes -o IdentityAgent=none prod true; }
fingerprint() { ssh-keygen -lf "$1" | cut -d' ' -f2; }
out=$(moin keys add "$work/anna.pub" --server prod 2>&1) && fail "moin keys add without --name stops" "$out"
said "it says to name the key" "--name <person>"
expect "moin keys add anna.pub --name anna --server prod" "anna may log in to prod" moin keys add "$work/anna.pub" --name anna --server prod
out=$(moin keys add "$work/bob.pub" --name anna --server prod 2>&1) && fail "a name on a second key stops" "$out"
said "it says the name is taken" "taken"
expect "moin keys --server prod lists anna by name" '"name": *"anna"' moin keys --server prod --json
expect "moin keys without --server lists every server, each by name" '"server": *"prod"' moin keys --json
anna || fail "anna logs in with her key"
pass "anna logs in with her key"
expect "moin keys rm anna --server prod" "anna can no longer log in" moin keys rm anna --server prod --yes
said "it lists what to change" "the bucket's secret key"
anna 2>/dev/null && fail "anna is out again"
pass "anna is out again"
cut -d' ' -f1,2 "$work/bob.pub" | ssh prod 'cat >> /root/.ssh/authorized_keys'
expect "a key without a name shows unknown, with the command that names it" "unknown.*SHA256:" moin keys --server prod
said "the command names it" "keys rename <fingerprint> <name> --server prod"
out=$(moin keys add "$work/bob.pub" --name bob --server prod 2>&1) && fail "moin keys add of a key that is there stops" "$out"
said "it says the key is there" "on prod already, as unknown"
expect "moin keys rename <fingerprint> bob gives the key a name, and says so" "The key SHA256:.* is now called bob" moin keys rename "$(fingerprint "$work/bob.pub")" bob --server prod
expect "moin keys lists bob by name" '"name": *"bob"' moin keys --server prod --json
echo "$(cut -d' ' -f1,2 "$work/anna.pub") bob" | ssh prod 'cat >> /root/.ssh/authorized_keys'
out=$(moin keys rm bob --server prod --yes 2>&1) && fail "two keys called bob, written by hand: moin keys rm bob stops" "$out"
said "it lists both keys and says to take one out by its fingerprint" "ssh-ed25519 SHA256:.*keys rm <fingerprint>"
expect "moin keys rm <fingerprint> takes anna's key out" "can no longer log in" moin keys rm "$(fingerprint "$work/anna.pub")" --server prod --yes
expect "moin keys rm bob takes bob out" "bob can no longer log in" moin keys rm bob --server prod --yes
ssh prod 'useradd -m -s /bin/bash ada && mkdir -p /home/ada/.ssh && cp /root/.ssh/authorized_keys /home/ada/.ssh/ && chown -R ada: /home/ada/.ssh && echo "ada ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/ada'
git_app hello "$hello"
cd "$work/$hello" || exit 1
# ada is a teammate: her own laptop, her own user on prod.
ada_moin() { XDG_CONFIG_HOME=$work/config-ada timeout 900 "$work/moin" "$@"; }
expect "ada adds prod as prod-ada: the server tells its name" "This is prod, with" ada_moin servers add prod-ada
expect "ada, a sudo user, deploys $hello: moin deploy --app $hello --server prod" "$hello v[0-9]+ is live" ada_moin deploy --app "$hello" --server prod
eventually 120 "hello answers over HTTPS" "hello from a sudo user" get "$hello_url/"
refuse "moin servers rm prod, the server as a word, never acts" "forgot prod" ada_moin servers rm prod
refuse "moin servers rm --server prod without a terminal and --yes forgets nothing" "forgot prod" ada_moin servers rm --server prod
expect "moin servers rm --server prod --yes, on ada's laptop" "forgot prod" ada_moin servers rm --server prod --yes

step "8. Images: a public one, a rollback"
whoami=whoami-$run
whoami_url=https://$whoami.$(dashed "$prod_ip").sslip.io
git_app whoami "$whoami"
cd "$work/$whoami" || exit 1
expect "moin deploy --app $whoami --server prod --image traefik/whoami:v1.10.2" "$whoami v[0-9]+ is live" moin deploy --app "$whoami" --server prod --image traefik/whoami:v1.10.2
eventually 120 "the public image answers over HTTPS" "Hostname:" get "$whoami_url/"
expect "moin deploy --app $whoami --server prod --image traefik/whoami:v1.10.3" "$whoami v[0-9]+ is live" moin deploy --app "$whoami" --server prod --image traefik/whoami:v1.10.3
eventually 60 "the new image answers" "Hostname:" get "$whoami_url/"
expect "moin rollback --app $whoami" "$whoami" moin rollback --app "$whoami" --server prod
eventually 60 "the old image answers after the rollback" "Hostname:" get "$whoami_url/"
cd "$work/$shop" || exit 1

step "9. A private registry on second: login, deploy, follow a tag"
registry=$second_ip:5000
reg_user=ada
reg_pass=e2e-registry-password
ssh second "docker run --rm httpd:2 htpasswd -Bbn $reg_user $reg_pass > /root/htpasswd && mkdir -p /root/auth && mv /root/htpasswd /root/auth/htpasswd && docker run -d --name registry -p 5000:5000 -v /root/auth:/auth -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=e2e -e REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd registry:2" >/dev/null 2>&1 || fail "start a registry with basic auth on second"
# Plain http: prod must trust this one address. Docker reloads it without a restart.
ssh prod "printf '{\"insecure-registries\":[\"$registry\"]}' > /etc/docker/daemon.json && systemctl reload docker" || fail "let prod's Docker use the registry over http"
# push_tag <tag> <upstream tag> puts a public image in the registry under a tag; out is its image ID.
push_tag() {
    ssh second "echo $reg_pass | docker login localhost:5000 -u $reg_user --password-stdin >/dev/null && docker pull -q traefik/whoami:$2 >/dev/null && docker tag traefik/whoami:$2 localhost:5000/e2e/whoami:$1 && docker push -q localhost:5000/e2e/whoami:$1 >/dev/null && docker image inspect --format '{{index .RepoDigests 0}}' localhost:5000/e2e/whoami:$1 | sed 's/.*@//'"
}
id1=$(push_tag main v1.10.2) || fail "push an image to the registry on second" "$id1"
pass "an image is in the registry on second"
expect "moin registry --server prod is logged in to none" "no registry" moin registry --server prod
expect "moin registry set $registry $reg_user --server prod" "prod pulls from $registry as $reg_user" sh -c "echo '$reg_pass' | '$work/moin' registry set $registry $reg_user --server prod"
expect "moin registry --server prod lists it" "$registry" moin registry --server prod --json
refuse "moin registry never shows the token" "$reg_pass" moin registry --json
reg_app=whoami-reg-$run
reg_url=https://$reg_app.$(dashed "$prod_ip").sslip.io
git_app whoami "$reg_app"
cd "$work/$reg_app" || exit 1
ref=$registry/e2e/whoami:main
expect "moin deploy --app $reg_app --server prod --image $ref" "$reg_app v[0-9]+ is live" moin deploy --app "$reg_app" --server prod --image "$ref"
eventually 120 "the app from the private registry answers" "Hostname:" get "$reg_url/"
running() { ssh prod "docker inspect --format '{{.Config.Image}}' \$(docker ps -q --filter name=$reg_app | head -1)"; }
expect "the app runs the image of the registry, built by moin" "^moin-$reg_app:" running
first=$(running)
expect "moin follow set --image $ref --app $reg_app" "$reg_app follows $ref" moin follow set --image "$ref" --app "$reg_app" --server prod
expect "moin follow --app $reg_app shows the image" "$ref" moin follow --app "$reg_app" --server prod --json
id2=$(push_tag main v1.10.3) || fail "push a new image under the same tag" "$id2"
[ "$id1" != "$id2" ] || fail "the second image differs from the first"
pass "a new image lies under the tag main"
moved() { now=$(running) && [ "$now" != "$first" ] && echo "$now"; }
eventually 180 "the server deployed the new image within 3 minutes" "^moin-$reg_app:" moved
eventually 60 "the app answers after it" "Hostname:" get "$reg_url/"
expect "moin follow rm --app $reg_app" "$reg_app no longer follows" moin follow rm --app "$reg_app" --server prod --yes
expect "moin registry rm $registry --server prod" "prod is logged out of $registry" moin registry rm "$registry" --server prod --yes
cd "$work/$shop" || exit 1

step "10. Alerts on the server itself, to a webhook on prod"
# Plain http is allowed to this machine only, so the catcher runs on prod.
ssh prod 'cat > /root/hook.py && systemd-run --unit e2e-hook python3 /root/hook.py 8098 /root/prod-hooks.log && touch /root/prod-hooks.log' <"$here/hook.py" >/dev/null 2>&1 || fail "start a webhook on prod"
prod_hooks() { ssh prod cat /root/prod-hooks.log; }
expect "moin alerts --server prod lists nobody" "Alerts nobody" moin alerts --server prod
expect "moin alerts add webhook --server prod sends a test alert" "A test alert went out" moin alerts add webhook --server prod --url http://127.0.0.1:8098/hook
eventually 30 "the webhook on prod got the test alert" "." prod_hooks
expect "moin alerts --server prod lists the webhook" "webhook" moin alerts --server prod --json
ssh prod 'truncate -s 0 /root/prod-hooks.log'
expect "moin alerts test --server prod" "." moin alerts test --server prod
eventually 30 "the webhook got that one too" "." prod_hooks
expect "moin alerts rm 1 --server prod" "Removed alert 1" moin alerts rm 1 --server prod --yes
refuse "moin alerts --server prod lists nothing" "webhook" moin alerts --server prod --json
ssh prod 'systemctl stop e2e-hook'

step "11. prod is gone: its copy on another server, with only your key"
# second never had prod's key. Its Caddy gives way to moin's own proxy.
cd "$work/$shop" || exit 1
ssh prod 'systemctl stop moin-daemon && rm /etc/moin/backup.key'
pass "prod's key is gone: only yours opens its copies now"
ssh second 'systemctl stop moin-watcher && docker rm -f proxy' >/dev/null
expect "moin servers add second --name second starts its daemon" "This is second" moin servers add second --name second --yes
expect "moin deploy --app $shop --server second puts $shop on a server that never had it" "$shop v[0-9]+ is live" moin deploy --app "$shop" --server second
set_bucket second
other=$(new_key)
expect "moin backups set --server second --public-key gives second another key" "backups confirm --server second" sh -c "'$work/moin' backups set --server second --public-key $(public_of "$other") </dev/null"
expect "moin backups --app $shop --server second --from prod lists prod's copies" "$copy" moin backups --app "$shop" --server second --from prod
[ "$(marks --server second 2>/dev/null)" = "" ] || fail "$shop on second starts without prod's data"
if out=$(moin backups restore --app "$shop" --server second --from prod --to "$copy" --yes </dev/null 2>&1); then
    fail "second cannot open prod's copy by itself" "the restore worked without your key:" "$out"
fi
said "second cannot open prod's copy by itself, and says how" "Open it with your backup key: .?moin backups restore --app $shop --server second --from prod --to $copy --key-file"
if out=$(echo "$other" | moin backups restore --app "$shop" --server second --from prod --to "$copy" --key-file - --yes 2>&1); then
    fail "another backup key opens nothing" "the restore worked with the key of second:" "$out"
fi
[ "$(marks --server second 2>/dev/null)" = "" ] || fail "a restore that could not open the copy changed nothing" "$(marks --server second) marks"
eventually 60 "another key opens nothing, nothing changed and $shop still runs" "^[0-9]+$" sql --server second 'SELECT count(*) FROM visits'
expect "moin backups restore --app $shop --server second --from prod --to $copy --key-file -, with your key" "is back at $copy" sh -c "echo '$key' | '$work/moin' backups restore --app $shop --server second --from prod --to $copy --key-file - --yes"
[ "$(marks --server second)" = 1 ] || fail "second has the data of prod's copy" "$(marks --server second) marks, the copy had 1"
pass "second has the data of prod's copy: 1 mark"
eventually 60 "$shop answers on second with them" "rows=" get "$second_shop_url/count"

step "12. second gets a new name, its copies from before stay"
if out=$(moin servers rename Web_2 --server second 2>&1); then
    fail "moin servers rename takes no name with capitals or _" "$out"
fi
said "moin servers rename says what a name is" "lowercase letters, digits and dashes"
before=$(moin backups add --app "$shop" --server second --json | json 'd[0]["copy"]')
[ -n "$before" ] || fail "moin backups add --app $shop --server second made a copy" "no copy in its --json"
pass "second has the copy $before under its old name"
expect "moin servers rename web-2 --server second" "second is called web-2 now" moin servers rename web-2 --server second
expect "the server keeps its old name in former_names" "former_names" ssh second cat /etc/moin/config.yml
expect "moin backups --app $shop --server web-2 lists the copy from before, in second/" "bucket · second/" moin backups --app "$shop" --server web-2
expect "moin backups restore --app $shop --server web-2 takes the copy from before" "is back at $before" moin backups restore --app "$shop" --server web-2 --to "$before" --yes

step "Coming, and added here when they land"
skip "moin secure --server prod, then moin unlock from the console" "being built"
skip "public SSH closed after the first deploy" "being built"
skip "moin follow set --repo <url> --branch main --app $shop --server prod" "being built"
skip "a write-only copy at moin cloud" "being built"

echo
echo "All steps passed in $(elapsed)."
