#!/bin/sh
# moin.run's own daily check of its backup. It brings the newest copy of
# its database back from the bucket into a spare file, checks the file and
# deletes it. If a step fails, it mails the owner right away. On Mondays a
# check that passed mails the last seven results, so a missing Monday mail
# means the check itself is broken.
# People who run moin never need it: moin checks your backups every day.
#
# restore-check.timer starts it every day. By hand, on the server, as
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

# One result as a line in restore-check.log. The file keeps the last seven.
note() {
	echo "$(date -u '+%Y-%m-%d %H:%M UTC') $1" >> restore-check.log
	tail -n 7 restore-check.log > restore-check.log.new
	mv restore-check.log.new restore-check.log
}

# One mail to the owner, with a subject and a text.
send_mail() {
	# The mail goes to the address moin.run sends from: its owner reads it.
	# Without a name like "moin <...>", only the address.
	to=$(setting EMAIL_FROM | sed 's/.*<\(.*\)>.*/\1/')
	account=$(setting CLOUDFLARE_ACCOUNT_ID)
	token=$(setting CLOUDFLARE_API_TOKEN)
	# Through Cloudflare Email Sending, like the site sends.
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

# If a step fails: delete the spare file, note it, mail the owner, stop.
fail() {
	echo "$1." >&2
	rm -f data/restore-check.db*
	note "failed: $1."
	send_mail "The restore check of moin.run failed" "$1. Details: journalctl -u restore-check. Again by hand: /opt/moin/restore-check.sh"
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

# 5. Delete the spare file and note the result.
rm -f data/restore-check.db*
note "passed: $workspaces workspaces."
echo "The restore check passed: the newest copy is whole and has $workspaces workspaces."

# 6. On Mondays, one mail that all is well, with the last seven results,
# one per line.
if [ "$(date -u +%u)" = 1 ]; then
	results=$(sed 's/$/\\n/' restore-check.log | tr -d '\n')
	send_mail "The restore check of moin.run passed" "The last results:\n$results"
fi
