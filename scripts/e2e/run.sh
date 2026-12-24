#!/usr/bin/env bash
set -uo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)
here=$repo/scripts/e2e

if [ -z "${SERVERS:-}" ]; then
    started=$(date +%s)
    elapsed() { local s=$(($(date +%s) - started)); printf '%dm%02ds' $((s / 60)) $((s % 60)); }
    E2E_WORK=$(mktemp -d "${TMPDIR:-/tmp}/moin-e2e.XXXXXX")
    export E2E_WORK
    echo "Building moin into $E2E_WORK"
    (cd "$repo" && go build -o "$E2E_WORK/moin" ./cmd/moin) || exit 1
    (cd "$repo" && go build -o "$E2E_WORK/age-keygen" filippo.io/age/cmd/age-keygen) || exit 1
    "$repo/scripts/test-servers.sh" 2 "$here/run.sh" || exit 1
    echo
    echo "11. Each starter guide, as written, from a computer of its own to a server of its own ($(elapsed))"
    if [ "${E2E_STARTERS:-1}" = 0 ]; then
        echo "  - the starter guides (skipped: E2E_STARTERS=0)"
    else
        "$here/starters.sh" || exit 1
    fi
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
tools=it-tools-$run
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
    out=$("$@" 2>&1)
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

git_app() {
    rm -rf "${work:?}/$2"
    cp -r "$here/$1" "$work/$2"
    git -C "$work/$2" init -q
    git -C "$work/$2" add .
    git -C "$work/$2" -c user.name=ada -c user.email=ada@example.com commit -qm v1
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
    local i
    for i in $(seq 40); do
        ssh second 'echo s3.bucket.create -name backups | docker exec -i bucket weed shell >/dev/null 2>&1; echo s3.bucket.list | docker exec -i bucket weed shell 2>/dev/null' | grep -q backups && break
        sleep 3
    done
    echo "second is ready"
}

step "Set up: prod $prod_ip, second $second_ip"
arch=$(ssh prod uname -m)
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
    ssh prod 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$server_moin"
    ssh prod 'curl -fsSL https://get.docker.com | sh >/dev/null 2>&1' ||
        fail "put moin on prod by hand"
    pass "the servers are linux/$arch: moin is on prod before moin server add"
fi
prepare_second >"$work/second.log" 2>&1 &
second_pid=$!

step "1. A new server, and a first deploy of $shop, with Postgres, from a fresh git repository"
git_app shop "$shop"
cd "$work/$shop" || exit 1
out=$(moin app deploy --app "$shop" --server prod 2>&1) && fail "moin app deploy to a server this computer does not know stops" "$out"
said "moin app deploy to a server this computer does not know says how to add it" "server add <user@host>"
out=$(moin server add "root@$prod_ip" 2>&1) && fail "moin server add without a terminal and without --name stops" "$out"
said "a new server gets no name made up: moin asks for --name" "server add root@$prod_ip --name <name>"
expect "moin server add root@$prod_ip --name prod sets up moin" "prod runs moin now|This is prod" moin server add "root@$prod_ip" --name prod --yes
expect "the servers file keeps the name and how to reach it" "^prod root@$prod_ip -$" cat "$XDG_CONFIG_HOME/moin/servers"
expect "moin app deploy --app $shop --server prod deploys" "$shop v[0-9]+ is live: $shop_url" moin app deploy --app "$shop" --server prod
said "the deploy found Postgres and points at its backups" "Postgres found. No backup yet"
eventually 180 "$shop answers on its instant address, over HTTPS" "shop v1 .*rows=[0-9]+" get "$shop_url/"
expect "$shop wrote a row in Postgres" "^[1-9][0-9]*$" rows

step "2. Everyday work on $shop"
sed -i 's/"v1"/"v2"/' index.js && commit v2
out=$(moin app deploy --app "$shop" 2>&1) && fail "moin app deploy without --server stops: moin never picks a server" "$out"
said "it prints the command to type" "moin app deploy --app $shop --server <server>"
expect "moin app deploy --app $shop --server prod deploys v2" "$shop v[0-9]+ is live" moin app deploy --app "$shop" --server prod
eventually 60 "v2 answers" "shop v2" get "$shop_url/"
git clone -q "$work/$shop" "$work/old-$shop" && git -C "$work/old-$shop" reset -q --hard HEAD~1
out=$(cd "$work/old-$shop" && moin app deploy --app "$shop" --server prod 2>&1) && fail "a folder without the live commit does not deploy: a deploy only moves forward" "$out"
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
expect "moin domain add shop.example.com --app $shop" "shop.example.com" moin domain add shop.example.com --app "$shop" --server prod
expect "moin domain lists it" "shop.example.com" moin domain --json
expect "moin domain rm shop.example.com --app $shop" "will stop answering on shop.example.com" moin domain rm shop.example.com --app "$shop" --server prod --yes
refuse "the domain is gone" "shop.example.com" moin domain --app "$shop" --server prod --json
expect "moin app rollback --app $shop --to v1" "$shop" moin app rollback --app "$shop" --server prod --to v1
eventually 60 "v1 answers again" "shop v1" get "$shop_url/"

step "3. Backups into a bucket on second, restore, undo"
wait "$second_pid" || fail "second could not be set up" "$(cat "$work/second.log")"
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
eventually 240 "the daemon took the first backup by itself" '"backups"' moin backup --app "$shop" --server prod --json
sql 'CREATE TABLE marks (id serial); INSERT INTO marks DEFAULT VALUES' >/dev/null || fail "write a mark into Postgres"
backup=$(moin backup add --app "$shop" --server prod --json | json 'd[0]["backup"]')
[ -n "$backup" ] || fail "moin backup add --app $shop made a backup" "no backup in its --json"
pass "moin backup add --app $shop made the backup $backup, with 1 mark in Postgres"
sql 'INSERT INTO marks DEFAULT VALUES; INSERT INTO marks DEFAULT VALUES' >/dev/null
[ "$(marks)" = 3 ] || fail "two more marks after the backup" "$(marks) marks"
pass "two more marks after the backup: 3"
expect "moin backup --app $shop lists the backup" "$backup" moin backup --app "$shop" --server prod
undo=$(moin backup restore --app "$shop" --server prod --to "$backup" --yes --json | json 'd["undo"]')
[ "$(marks)" = 1 ] || fail "moin backup restore --app $shop --to $backup" "$(marks) marks, the backup had 1"
pass "moin backup restore --app $shop --to $backup: 1 mark, as in the backup"
eventually 60 "$shop answers after the restore" "rows=" get "$shop_url/count"
expect "moin backup restore --app $shop --to $undo" "is back at" moin backup restore --app "$shop" --server prod --to "$undo" --yes
[ "$(marks)" = 3 ] || fail "the undo brought the marks back" "$(marks) marks, before the restore there were 3"
pass "the undo brought the marks back: 3"

step "4. Every backup is encrypted, and your key opens it"
expect "the backups lie in the bucket as .age files" "$backup\\.dump\\.age" in_bucket
refuse "and none of them plain" '\.dump$' in_bucket
expect "what lies there is an age file, not a dump" "^age-encryption.org/v1" sh -c "ssh prod moin here bucket key send $shop --db postgres-db --backup $backup | head -c 21"
eventually 240 "the daily check restored a backup with the server's key" '"checked_backup"' moin backup --app "$shop" --server prod --json
refuse "the check found nothing wrong" '"check_error"' moin backup --app "$shop" --server prod --json
expect "moin backup confirm --server prod opens a fresh backup here, with your key" "Your key opens every backup of prod" sh -c "echo '$key' | '$work/moin' backup confirm --server prod --key-file -"
expect "moin backup --server prod says the key is confirmed" '"confirmed": *true' moin backup --server prod --json
refuse "moin no longer asks for it" "backup key" moin

step "5. An app of the catalog"
cd "$work" || exit 1
expect "moin app deploy --app $tools --server prod --catalog it-tools" "$tools v[0-9]+ is live" moin app deploy --app "$tools" --server prod --catalog it-tools
eventually 120 "it-tools answers over HTTPS" "<html|<!DOCTYPE" get "$tools_url/"
cd "$work/$shop" || exit 1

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
anna 2>/dev/null && fail "anna is out again"
pass "anna is out again"
cut -d' ' -f1,2 "$work/bob.pub" | ssh prod 'cat >> /root/.ssh/authorized_keys'
expect "a key without a name shows unknown, with the command that names it" "unknown.*SHA256:" moin key --server prod
said "the command names it" "key rm <fingerprint> --server prod"
out=$(moin key add "$work/bob.pub" --name bob --server prod 2>&1) && fail "moin key add of a key that is there stops" "$out"
said "it says the key is there" "on prod already, as unknown"
expect "moin key rm <fingerprint> takes the unnamed key out" "can no longer log in" moin key rm "$(fingerprint "$work/bob.pub")" --server prod --yes
expect "moin key add bob.pub --name bob adds it again, by name" "bob" moin key add "$work/bob.pub" --name bob --server prod
expect "moin key lists bob by name" '"name": *"bob"' moin key --server prod --json
echo "$(cut -d' ' -f1,2 "$work/anna.pub") bob" | ssh prod 'cat >> /root/.ssh/authorized_keys'
out=$(moin key rm bob --server prod --yes 2>&1) && fail "two keys called bob, written by hand: moin key rm bob stops" "$out"
said "it lists both keys and says to take one out by its fingerprint" "ssh-ed25519 SHA256:.*key rm <fingerprint>"
expect "moin key rm <fingerprint> takes anna's key out" "can no longer log in" moin key rm "$(fingerprint "$work/anna.pub")" --server prod --yes
expect "moin key rm bob takes bob out" "bob can no longer log in" moin key rm bob --server prod --yes
ssh prod 'useradd -m -s /bin/bash ada && mkdir -p /home/ada/.ssh && cp /root/.ssh/authorized_keys /home/ada/.ssh/ && chown -R ada: /home/ada/.ssh && echo "ada ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/ada'
git_app hello "$hello"
cd "$work/$hello" || exit 1
ada_moin() { XDG_CONFIG_HOME=$work/config-ada timeout 900 "$work/moin" "$@"; }
expect "ada adds prod as prod-ada: the server tells its name" "This is prod, with" ada_moin server add prod-ada
expect "ada, a sudo user, deploys $hello: moin app deploy --app $hello --server prod" "$hello v[0-9]+ is live" ada_moin app deploy --app "$hello" --server prod
eventually 120 "hello answers over HTTPS" "hello from a sudo user" get "$hello_url/"
refuse "moin server rm prod, the server as a word, never acts" "forgot prod" ada_moin server rm prod
refuse "moin server rm --server prod without a terminal and --yes forgets nothing" "forgot prod" ada_moin server rm --server prod
out=$(ada_moin server rm --server prod --yes 2>&1) && fail "moin server rm --server prod --yes stops when apps still run" "$out"
said "it says apps still run and must be removed first" "still has .* Remove them first"
expect "moin server rm --server prod --force --yes, on ada's computer" "forgot prod" ada_moin server rm --server prod --force --yes

step "7. Images: a public one, a rollback"
whoami=whoami-$run
whoami_url=https://$whoami.$(dashed "$prod_ip").sslip.io
git_app whoami "$whoami"
cd "$work/$whoami" || exit 1
expect "moin app deploy --app $whoami --server prod --image traefik/whoami:v1.10.2" "$whoami v[0-9]+ is live" moin app deploy --app "$whoami" --server prod --image traefik/whoami:v1.10.2
eventually 120 "the public image answers over HTTPS" "Hostname:" get "$whoami_url/"
expect "moin app deploy --app $whoami --server prod --image traefik/whoami:v1.10.3" "$whoami v[0-9]+ is live" moin app deploy --app "$whoami" --server prod --image traefik/whoami:v1.10.3
eventually 60 "the new image answers" "Hostname:" get "$whoami_url/"
expect "moin app rollback --app $whoami" "$whoami" moin app rollback --app "$whoami" --server prod
eventually 60 "the old image answers after the rollback" "Hostname:" get "$whoami_url/"
cd "$work/$shop" || exit 1

step "8. A private registry on second: login, deploy, follow a tag"
registry=$second_ip:5000
reg_user=ada
reg_pass=e2e-registry-password
ssh second "docker run --rm httpd:2 htpasswd -Bbn $reg_user $reg_pass > /root/htpasswd && mkdir -p /root/auth && mv /root/htpasswd /root/auth/htpasswd && docker run -d --name registry -p 5000:5000 -v /root/auth:/auth -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=e2e -e REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd registry:2" >/dev/null 2>&1 || fail "start a registry with basic auth on second"
ssh prod "printf '{\"insecure-registries\":[\"$registry\"]}' > /etc/docker/daemon.json && systemctl reload docker" || fail "let prod's Docker use the registry over http"
push_tag() {
    ssh second "echo $reg_pass | docker login localhost:5000 -u $reg_user --password-stdin >/dev/null && docker pull -q traefik/whoami:$2 >/dev/null && docker tag traefik/whoami:$2 localhost:5000/e2e/whoami:$1 && docker push -q localhost:5000/e2e/whoami:$1 >/dev/null && docker image inspect --format '{{index .RepoDigests 0}}' localhost:5000/e2e/whoami:$1 | sed 's/.*@//'"
}
id1=$(push_tag main v1.10.2) || fail "push an image to the registry on second" "$id1"
pass "an image is in the registry on second"
expect "moin registry --server prod is logged in to none" "no registry" moin registry --server prod
expect "moin registry add $registry $reg_user --server prod" "prod pulls from $registry as $reg_user" sh -c "echo '$reg_pass' | '$work/moin' registry add $registry $reg_user --server prod"
expect "moin registry --server prod lists it" "$registry" moin registry --server prod --json
refuse "moin registry never shows the token" "$reg_pass" moin registry --json
reg_app=whoami-reg-$run
reg_url=https://$reg_app.$(dashed "$prod_ip").sslip.io
git_app whoami "$reg_app"
cd "$work/$reg_app" || exit 1
ref=$registry/e2e/whoami:main
expect "moin app deploy --app $reg_app --server prod --image $ref" "$reg_app v[0-9]+ is live" moin app deploy --app "$reg_app" --server prod --image "$ref"
eventually 120 "the app from the private registry answers" "Hostname:" get "$reg_url/"
running() { ssh prod "docker inspect --format '{{.Config.Image}}' \$(docker ps -q --filter name=$reg_app | head -1)"; }
expect "the app runs the image of the registry, pinned by moin" "^$reg_app:" running
first=$(running)
expect "moin follow add --image $ref --app $reg_app" "$reg_app follows $ref" moin follow add --image "$ref" --app "$reg_app" --server prod
expect "moin follow --app $reg_app shows the image" "$ref" moin follow --app "$reg_app" --server prod --json
id2=$(push_tag main v1.10.3) || fail "push a new image under the same tag" "$id2"
[ "$id1" != "$id2" ] || fail "the second image differs from the first"
pass "a new image lies under the tag main"
moved() { now=$(running) && [ "$now" != "$first" ] && echo "$now"; }
eventually 180 "the server deployed the new image within 3 minutes" "^$reg_app:" moved
eventually 60 "the app answers after it" "Hostname:" get "$reg_url/"
expect "moin follow rm --app $reg_app" "$reg_app no longer follows" moin follow rm --app "$reg_app" --server prod --yes
expect "moin registry rm $registry --server prod" "prod is logged out of $registry" moin registry rm "$registry" --server prod --yes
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
ssh prod 'systemctl stop e2e-hook'

step "10. prod is gone: its backup on another server, with only your key"
cd "$work/$shop" || exit 1
ssh prod 'systemctl stop moin-daemon && rm /etc/moin/backup.key'
pass "prod's key is gone: only yours opens its backups now"
expect "moin server add second --name second starts its daemon" "This is second" moin server add second --name second --yes
expect "moin app deploy --app $shop --server second puts $shop on a server that never had it" "$shop v[0-9]+ is live" moin app deploy --app "$shop" --server second
set_bucket second
other=$(new_key)
expect "moin backup set --server second --public-key gives second another key" "backup confirm --server second" sh -c "'$work/moin' backup set --server second --public-key $(public_of "$other") </dev/null"
expect "moin backup --app $shop --server second --from prod lists prod's backups" "$backup" moin backup --app "$shop" --server second --from prod
[ "$(marks --server second 2>/dev/null)" = "" ] || fail "$shop on second starts without prod's data"
if out=$(moin backup restore --app "$shop" --server second --from prod --to "$backup" --yes </dev/null 2>&1); then
    fail "second cannot open prod's backup by itself" "the restore worked without your key:" "$out"
fi
said "second cannot open prod's backup by itself, and says how" "Open it with your backup key: .?moin backup restore --app $shop --server second --from prod --to $backup --key-file"
if out=$(echo "$other" | moin backup restore --app "$shop" --server second --from prod --to "$backup" --key-file - --yes 2>&1); then
    fail "another backup key opens nothing" "the restore worked with the key of second:" "$out"
fi
[ "$(marks --server second 2>/dev/null)" = "" ] || fail "a restore that could not open the backup changed nothing" "$(marks --server second) marks"
eventually 60 "another key opens nothing, nothing changed and $shop still runs" "^[0-9]+$" sql --server second 'SELECT count(*) FROM visits'
expect "moin backup restore --app $shop --server second --from prod --to $backup --key-file -, with your key" "is back at $backup" sh -c "echo '$key' | '$work/moin' backup restore --app $shop --server second --from prod --to $backup --key-file - --yes"
[ "$(marks --server second)" = 1 ] || fail "second has the data of prod's backup" "$(marks --server second) marks, the backup had 1"
pass "second has the data of prod's backup: 1 mark"
eventually 60 "$shop answers on second with them" "rows=" get "$second_shop_url/count"

echo
echo "Steps 1-10 passed in $(elapsed)."
