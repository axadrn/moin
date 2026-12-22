#!/usr/bin/env bash
set -euo pipefail

count=${1:-}
if [[ ! $count =~ ^[1-9][0-9]*$ ]]; then
    echo 'Usage: scripts/test-servers.sh <count> [command...]' >&2
    exit 2
fi
shift

export HCLOUD_CONTEXT=moin-test
key=$HOME/.ssh/id_ed25519.pub
run=$(date +%s)-$$

delete_servers() {
    local servers i
    for i in 1 2 3; do
        if servers=$(hcloud server list -l "test-run=$run" -o noheader -o columns=id); then
            [ -z "$servers" ] || hcloud server delete $servers || true
            if servers=$(hcloud server list -l "test-run=$run" -o noheader -o columns=id); then
                echo "Servers left from this run: $(wc -w <<<"$servers")"
                [ -z "$servers" ] && return 0
            fi
        fi
        sleep 3
    done
    echo "Could not confirm server deletion for test-run=$run." >&2
}
trap delete_servers EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

fingerprint=$(ssh-keygen -E md5 -lf "$key" | awk '{print $2}' | cut -d: -f2-)
key_name=$(hcloud ssh-key list -o noheader -o columns=fingerprint,name | awk -v f="$fingerprint" '$1 == f {print $2}')
if [ -z "$key_name" ]; then
    key_name=moin-test
    hcloud ssh-key create --name "$key_name" --public-key-from-file "$key" >/dev/null
fi

create_server() {
    local name=$1 type=$2 location
    for location in "${locations[@]}"; do
        if hcloud server create --name "$name" --type "$type" --location "$location" \
            --image ubuntu-24.04 --ssh-key "$key_name" --label "test-run=$run" >/dev/null; then
            echo "$name: $type in $location"
            return 0
        fi
    done
    return 1
}

types=(cax11 cx23)
locations=(fsn1 nbg1 hel1)
SERVERS=
for type in "${types[@]}"; do
    SERVERS=
    ok=1
    for i in $(seq "$count"); do
        if create_server "test-$run-$i" "$type"; then
            SERVERS+="$(hcloud server ip "test-$run-$i") "
        else
            ok=0
            break
        fi
    done
    if [ "$ok" = 1 ]; then
        break
    fi
    servers=$(hcloud server list -l "test-run=$run" -o noheader -o columns=id)
    [ -n "$servers" ] && hcloud server delete $servers >/dev/null
    SERVERS=
done
if [ -z "$SERVERS" ]; then
    echo "no $count servers could be booked." >&2
    exit 1
fi
export SERVERS=${SERVERS% }

export SSH_OPTIONS='-o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR'

for server in $SERVERS; do
    tries=0
    until ssh $SSH_OPTIONS "root@$server" true; do
        tries=$((tries + 1))
        if [ "$tries" -ge 30 ]; then
            echo "Could not reach a server over ssh." >&2
            exit 1
        fi
        sleep 5
    done
    ssh $SSH_OPTIONS "root@$server" cloud-init status --wait >/dev/null || true
done

if [ "$#" -gt 0 ]; then
    bash -c "$*"
else
    for server in $SERVERS; do
        ssh $SSH_OPTIONS "root@$server" uname -m
    done
fi
