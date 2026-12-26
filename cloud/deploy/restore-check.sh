#!/bin/sh
set -eu

cd "$(dirname "$0")"

if [ ! -f .env ]; then
	echo "There is no .env here. Nothing was checked." >&2
	exit 1
fi

setting() {
	sed -n "s/^$1=//p" .env | tail -n 1 | tr -d "\"'"
}

json_escape() {
	printf '%s' "$1" | tr -d '\r' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' | awk '{if (NR > 1) printf "\\n"; printf "%s", $0}'
}

send_mail() {
	raw_to=$(setting EMAIL_FROM | sed 's/.*<\(.*\)>.*/\1/')
	to=$(json_escape "$raw_to")
	account=$(setting CLOUDFLARE_ACCOUNT_ID)
	token=$(json_escape "$(setting CLOUDFLARE_API_TOKEN)")
	subject=$(json_escape "$1")
	text=$(json_escape "$2")
	payload="{\"from\":{\"address\":\"$to\"},\"to\":\"$to\",\"subject\":\"$subject\",\"text\":\"$text\"}"
	if printf 'header = "Authorization: Bearer %s"\n' "$token" | curl -fsS -o /dev/null \
		-K - \
		-H "Content-Type: application/json" \
		-d "$payload" \
		"https://api.cloudflare.com/client/v4/accounts/$account/email/sending/send"; then
		echo "A mail went to $raw_to."
	else
		echo "The mail to $raw_to did not go out." >&2
	fi
}

fail() {
	echo "$1." >&2
	send_mail "cloud.moin.run backup check: FAILED" "$1.
Details: journalctl -u restore-check
Again by hand: /opt/moin/restore-check.sh"
	exit 1
}

if [ ! -f image ]; then
	fail "There is no image file here"
fi
MOIN_IMAGE=$(cat image)
if [ -z "$MOIN_IMAGE" ]; then
	fail "The image file is empty"
fi
export MOIN_IMAGE

if [ -f db-backup.key ]; then
	chmod 600 db-backup.key
	workspaces=$(docker compose run --pull never --rm --no-deps -T -v "$PWD/db-backup.key:/run/db-backup.key:ro" cloud ./cloud restore-check --key-file /run/db-backup.key) || fail "The newest encrypted backup could not be restored and checked"
else
	workspaces=$(docker compose run --pull never --rm --no-deps -T cloud ./cloud restore-check) || fail "The newest encrypted backup could not be restored and checked"
fi
workspaces=$(printf '%s' "$workspaces" | tr -d '\r\n')
[ -n "$workspaces" ] && [ "$workspaces" -gt 0 ] || fail "The restored backup has no workspaces"

echo "The restore check passed: the newest backup is whole and has $workspaces workspaces."
send_mail "cloud.moin.run backup check: OK" "Restored: the newest encrypted backup of the database, from its bucket.
Integrity: ok
Workspaces: $workspaces"
