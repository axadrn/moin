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

send_mail() {
	to=$(setting EMAIL_FROM | sed 's/.*<\(.*\)>.*/\1/')
	account=$(setting CLOUDFLARE_ACCOUNT_ID)
	token=$(setting CLOUDFLARE_API_TOKEN)
	if curl -fsS -o /dev/null \
		-H "Authorization: Bearer $token" \
		-H "Content-Type: application/json" \
		-d "{\"from\":{\"address\":\"$to\"},\"to\":\"$to\",\"subject\":\"$1\",\"text\":\"$2\"}" \
		"https://api.cloudflare.com/client/v4/accounts/$account/email/sending/send"; then
		echo "A mail went to $to."
	else
		echo "The mail to $to did not go out." >&2
	fi
}

fail() {
	echo "$1." >&2
	rm -f data/restore-check.db*
	send_mail "cloud.moin.run backup check: FAILED" "$1.\nDetails: journalctl -u restore-check\nAgain by hand: /opt/moin/restore-check.sh"
	exit 1
}

rm -f data/restore-check.db*

docker compose run --rm --no-deps -T litestream restore -o /data/restore-check.db /data/cloud.db || fail "Litestream could not restore the newest backup"

integrity=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 litestream /data/restore-check.db "PRAGMA integrity_check") || fail "SQLite could not read the restored backup"
if [ "$integrity" != ok ]; then
	echo "$integrity" >&2
	fail "The restored backup is damaged"
fi

workspaces=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 litestream /data/restore-check.db "SELECT count(*) FROM workspaces") || fail "The restored backup has no table of workspaces"
[ "$workspaces" -gt 0 ] || fail "The restored backup has no workspaces"

rm -f data/restore-check.db*
echo "The restore check passed: the newest backup is whole and has $workspaces workspaces."
send_mail "cloud.moin.run backup check: OK" "Restored: the newest backup of the database, from its bucket.\nIntegrity: ok\nWorkspaces: $workspaces"
