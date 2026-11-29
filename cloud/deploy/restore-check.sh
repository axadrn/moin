#!/bin/sh
# moin.run's own weekly check of its backup. It brings the newest copy of
# its database back from the bucket into a spare file, checks the file and
# deletes it. If a step fails, it mails the owner.
# People who run moin never need it: moin checks your backups every day.
#
# restore-check.timer starts it once a week. By hand, on the server, as
# root: /opt/moin/restore-check.sh
# How it works: cloud/content/docs/shipping.md
set -eu

# Everything happens next to this script, in /opt/moin.
cd "$(dirname "$0")"

# The settings are a plain file next to this script.
if [ ! -f .env ]; then
	echo "There is no .env here. Nothing was checked." >&2
	exit 1
fi

# One setting of .env, without quotes.
setting() {
	sed -n "s/^$1=//p" .env | tail -n 1 | tr -d "\"'"
}

# If a step fails: delete the spare file, mail the owner, say so and stop.
fail() {
	echo "$1." >&2
	rm -f data/restore-check.db*
	# The mail goes to the address moin.run sends from: its owner reads it.
	# Without a name like "moin <...>", only the address.
	to=$(setting EMAIL_FROM | sed 's/.*<\(.*\)>.*/\1/')
	account=$(setting CLOUDFLARE_ACCOUNT_ID)
	token=$(setting CLOUDFLARE_API_TOKEN)
	subject="The restore check of moin.run failed"
	text="$1. Details: journalctl -u restore-check. Again by hand: /opt/moin/restore-check.sh"
	# One mail through Cloudflare Email Sending, like the site sends.
	if curl -fsS -o /dev/null \
		-H "Authorization: Bearer $token" \
		-H "Content-Type: application/json" \
		-d "{\"from\":{\"address\":\"$to\"},\"to\":\"$to\",\"subject\":\"$subject\",\"text\":\"$text\"}" \
		"https://api.cloudflare.com/client/v4/accounts/$account/email/sending/send"; then
		echo "A mail went to $to." >&2
	else
		echo "The mail to $to did not go out either." >&2
	fi
	exit 1
}

# 1. No spare file of an earlier run.
rm -f data/restore-check.db*

# 2. Bring the newest copy back from the bucket into the spare file. The
# litestream service of compose.yml does it: the same image, the same
# settings, the same bucket. It sees data/ as /data.
docker compose run --rm --no-deps -T litestream restore -o /data/restore-check.db /data/cloud.db || fail "Litestream could not restore the newest copy"

# 3. SQLite checks the whole file. The litestream image has sqlite3.
integrity=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 litestream /data/restore-check.db "PRAGMA integrity_check") || fail "SQLite could not read the restored copy"
if [ "$integrity" != ok ]; then
	echo "$integrity" >&2
	fail "The restored copy is damaged"
fi

# 4. The copy must have workspaces.
workspaces=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 litestream /data/restore-check.db "SELECT count(*) FROM workspaces") || fail "The restored copy has no table of workspaces"
[ "$workspaces" -gt 0 ] || fail "The restored copy has no workspaces"

# 5. Delete the spare file.
rm -f data/restore-check.db*
echo "The restore check passed: the newest copy is whole and has $workspaces workspaces."
