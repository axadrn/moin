#!/usr/bin/env bash
set -uo pipefail

repo=$(cd "$(dirname "$0")/../.." && pwd)

if [ -z "${E2E_WORK:-}" ]; then
    E2E_WORK=$(mktemp -d "${TMPDIR:-/tmp}/moin-catalog.XXXXXX")
    export E2E_WORK
    trap 'rm -rf "$E2E_WORK"' EXIT
    (cd "$repo" && CGO_ENABLED=0 go build -o "$E2E_WORK/moin" ./cmd/moin) || exit 1
fi

if [ -z "${SERVERS:-}" ]; then
    types="cx43 ccx23"
    [ "$(cd "$repo" && go env GOARCH)" = arm64 ] && types="cax31 cax21"
    SERVER_TYPES=${SERVER_TYPES:-$types} "$repo/scripts/test-servers.sh" 2 "$repo/scripts/e2e/catalog.sh" "$@"
    exit
fi

work=$E2E_WORK
read -ra ips <<<"$SERVERS"
export XDG_CONFIG_HOME=$work/config
exec </dev/null

{
    for i in "${!ips[@]}"; do printf 'Host s%s\n  HostName %s\n' "$i" "${ips[$i]}"; done
    printf 'Host *\n  User root\n  BatchMode yes\n  ConnectTimeout 10\n  StrictHostKeyChecking no\n  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n'
} >"$work/ssh_config"
mkdir -p "$work/bin"
printf '#!/bin/sh\nexec %s -F %s "$@"\n' "$(command -v ssh)" "$work/ssh_config" >"$work/bin/ssh"
chmod +x "$work/bin/ssh"
export PATH=$work/bin:$PATH

moin() { timeout 1200 "$work/moin" "$@"; }

within() {
    local until=$(($(date +%s) + $1))
    shift
    until "$@"; do
        [ "$(date +%s)" -ge "$until" ] && return 1
        sleep 5
    done
}

answers() {
    code=$(curl -ks --max-time 20 -o "$1/body" -w '%{http_code}' "https://$2/")
    [[ $code =~ ^[234] ]] && ! grep -qx '404 page not found' "$1/body"
}

settled() {
    ssh "$1" "docker ps -aq --filter label=com.docker.compose.project=$2 | xargs docker inspect -f '{{.Name}} {{.State.Status}} {{.State.ExitCode}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} {{.RestartCount}} {{.State.StartedAt}}'" >"$3/containers" 2>&1 || return 1
    python3 - "$3/containers" <<'P'
import datetime, sys
now = datetime.datetime.now(datetime.timezone.utc)
rows = [line.split() for line in open(sys.argv[1])]
def fine(row):
    name, status, code, health, restarts, started = row
    if status == "exited":
        return code == "0"
    age = now - datetime.datetime.fromisoformat(started[:19] + "+00:00")
    return status == "running" and health in ("none", "healthy") and age.total_seconds() > 40
sys.exit(not rows or not all(fine(row) for row in rows))
P
}

deploy_app() {
    local server=$1 ip=$2 app=$3 dir=$4 domain name size
    domain=$app.${ip//./-}.sslip.io
    git -C "$dir" init -q -b main
    cd "$dir" || return 1
    moin init --catalog "$app" --dir . --app "$app" --server "$server" --domain "$domain" --backups off --yes --json >init.json || return 1
    for name in $(python3 -c 'import json; print(*json.load(open("init.json")).get("secrets") or [])'); do
        size=32
        [[ $name == *_HEX16 ]] && size=16
        openssl rand -hex "$size" | moin env set "$name" --app "$app" --server "$server" || return 1
    done
    git add compose.yml moin.yml
    git -c user.name=e2e -c user.email=e2e@example.com commit -qm "$app"
    moin app deploy || return 1
    within 300 answers "$dir" "$domain" || { echo "no answer over HTTPS, last status $code"; return 1; }
    within 240 settled "$server" "$app" "$dir" || { echo "the containers do not settle"; cat containers; return 1; }
}

run_app() {
    local server=$1 ip=$2 app=$3 dir=$work/$3 started
    started=$(date +%s)
    mkdir -p "$dir"
    if (deploy_app "$server" "$ip" "$app" "$dir") >"$dir/log" 2>&1; then
        echo "  ✓ $app ($(($(date +%s) - started))s, HTTP $(curl -ks -o /dev/null --max-time 20 -w '%{http_code}' "https://$app.${ip//./-}.sslip.io/"), restarts $(awk '{n+=$5} END {print n+0}' "$dir/containers"))"
    else
        {
            echo "  ✗ $app"
            tail -25 "$dir/log"
            ssh "$server" "for c in \$(docker ps -aq --filter label=com.docker.compose.project=$app); do docker inspect -f '== {{.Name}} {{.State.Status}}' \$c; docker logs --tail 15 \$c 2>&1; done"
        } | cut -c1-400 | sed '2,$s/^/      /'
        echo "$app" >>"$work/failed"
    fi
    moin app rm --app "$app" --server "$server" --yes >/dev/null 2>&1
    ssh "$server" 'docker image prune -af' >/dev/null 2>&1
}

apps=("$@")
[ ${#apps[@]} -gt 0 ] || mapfile -t apps < <(cd "$repo/catalog" && ls -d */ | tr -d /)

for i in "${!ips[@]}"; do
    moin server add "root@s$i" --name "s$i" --yes >"$work/s$i.log" 2>&1 || { cat "$work/s$i.log"; exit 1; }
done
for i in "${!ips[@]}"; do
    (for ((n = i; n < ${#apps[@]}; n += ${#ips[@]})); do run_app "s$i" "${ips[$i]}" "${apps[$n]}"; done) &
done
wait

if [ -s "$work/failed" ]; then
    echo "Failed: $(tr '\n' ' ' <"$work/failed")"
    exit 1
fi
echo "All ${#apps[@]} catalog apps deploy, answer and stay up."
