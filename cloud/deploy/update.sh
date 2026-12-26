#!/bin/sh
set -eu

cd "$(dirname "$0")"

releases=https://github.com/axadrn/moin/releases
files="compose.yml compose.tunnel.yml env.example update.sh restore-check.sh restore-check.service restore-check.timer"

if [ ! -f .env ]; then
	echo "There is no .env here. Write the env vars into $(pwd)/.env first. env.example names them." >&2
	exit 1
fi

version=${1:-}
if [ -z "$version" ]; then
	latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$releases/latest")
	version=${latest##*/}
fi
echo "Version $version"

rm -rf new
mkdir new
for file in SHA256SUMS SHA256SUMS.sshsig; do
	curl -fsSL "$releases/download/$version/$file" -o "new/$file"
done

cat > new/allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
if ! ssh-keygen -Y verify -f new/allowed_signers -I moin-release -n moin-release -s new/SHA256SUMS.sshsig < new/SHA256SUMS; then
	echo "$version carries no signature of the release key. Nothing changed." >&2
	exit 1
fi

digest=$(awk -v image="ghcr.io/axadrn/moin:$version" '$2 == image { print $1 }' new/SHA256SUMS)
if [ -z "$digest" ]; then
	echo "$version names no image of moin cloud. Nothing changed." >&2
	exit 1
fi
image="ghcr.io/axadrn/moin@sha256:$digest"
if ! docker pull "$image"; then
	echo "The image of $version does not download. Nothing changed." >&2
	exit 1
fi

container=$(docker create "$image")
if ! docker cp "$container:/deploy/." new/; then
	docker rm "$container" > /dev/null
	echo "The image of $version has no files in /deploy. Nothing changed." >&2
	exit 1
fi
docker rm "$container" > /dev/null
for file in $files; do
	if [ ! -f "new/$file" ]; then
		echo "The image of $version has no $file. Nothing changed." >&2
		exit 1
	fi
done
echo "$version" > new/version
echo "$image" > new/image

rm -rf previous
mkdir previous
for file in $files version image; do
	if [ -f "$file" ]; then
		cp "$file" previous/
	fi
done

roll_back() {
	echo "$1. $version is not live." >&2
	if [ ! -f previous/image ] || [ ! -f data/cloud.db ]; then
		echo "There is no earlier running version to start again." >&2
		exit 1
	fi
	for file in $files version image; do
		if [ -f "previous/$file" ]; then
			mv "previous/$file" .
		fi
	done
	MOIN_IMAGE=$(cat image)
	export MOIN_IMAGE
	if docker compose up -d --remove-orphans --wait --wait-timeout 120; then
		echo "The previous version, $(cat version), runs again." >&2
	else
		echo "The previous version, $(cat version), does not start either. Look at MOIN_IMAGE=\$(cat image) docker compose ps." >&2
	fi
	exit 1
}

for file in $files version image; do
	mv "new/$file" .
done
chmod 755 update.sh restore-check.sh
if [ -f db-backup.key ]; then
	chmod 600 db-backup.key
fi
rm -rf new
MOIN_IMAGE=$(cat image)
export MOIN_IMAGE

docker compose pull || roll_back "The images do not download"

docker compose run --rm --no-deps -T cloud ./cloud preflight || roll_back "The preflight failed"

if [ ! -f data/cloud.db ]; then
	if [ -f db-backup.key ]; then
		docker compose run --rm --no-deps -T -v "$PWD/db-backup.key:/run/db-backup.key:ro" cloud ./cloud restore --if-missing --if-backup-exists --key-file /run/db-backup.key || roll_back "Could not restore the database"
	else
		docker compose run --rm --no-deps -T cloud ./cloud restore --if-missing --if-backup-exists || roll_back "Could not restore the database"
	fi
fi

docker compose up -d --remove-orphans --wait --wait-timeout 120 || roll_back "The new version does not start"

curl -fsS -o /dev/null --retry 10 --retry-delay 3 --retry-all-errors http://127.0.0.1:8090/healthz || roll_back "The cloud server does not answer"
echo "$version is live."

cp restore-check.service restore-check.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now restore-check.timer
echo "The restore check runs every day."
