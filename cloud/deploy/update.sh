#!/bin/sh
# moin.run's own script: it puts a release of the site on its server.
# People who run moin never need it. They update with `moin update --server <server>`.
#
# On the server, as root: /opt/moin/update.sh [version]
# Without a version it takes the newest release.
# How it works, step by step: cloud/content/docs/shipping.md
set -eu

# Everything happens next to this script, in /opt/moin.
cd "$(dirname "$0")"

# Where the releases are, and the files of the site, which each release
# carries in its image, in /deploy.
releases=https://github.com/axadrn/moin/releases
files="compose.yml compose.tunnel.yml litestream.yml env.example update.sh restore-check.sh restore-check.service restore-check.timer"

# The env vars are a plain file next to this script.
if [ ! -f .env ]; then
	echo "There is no .env here. Write the env vars into $(pwd)/.env first. env.example names them." >&2
	exit 1
fi

# 1. The version: the argument, else the newest release.
version=${1:-}
if [ -z "$version" ]; then
	latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$releases/latest")
	version=${latest##*/}
fi
echo "Version $version"

# 2. Download its SHA256SUMS and the signature into new/.
rm -rf new
mkdir new
for file in SHA256SUMS SHA256SUMS.sshsig; do
	curl -fsSL "$releases/download/$version/$file" -o "new/$file"
done

# 3. Check that the release key signed SHA256SUMS. These are its public
# keys, the same as in internal/build/release.go.
cat > new/allowed_signers << 'KEYS'
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHZMF3btxHJfEbOLX18SK74qTn0WuUetbX1hHSiEsNyw
moin-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICtglRxa7QWCtSE+7Pvtv0fy2TcTuvoxj3OvBGYlAyoU
KEYS
if ! ssh-keygen -Y verify -f new/allowed_signers -I moin-release -n moin-release -s new/SHA256SUMS.sshsig < new/SHA256SUMS; then
	echo "$version carries no signature of the release key. Nothing changed." >&2
	exit 1
fi

# 4. Download the image of the site, by the digest SHA256SUMS names for it.
digest=$(awk -v image="ghcr.io/axadrn/moin:$version" '$2 == image { print $1 }' new/SHA256SUMS)
if [ -z "$digest" ]; then
	echo "$version names no image of the site. Nothing changed." >&2
	exit 1
fi
image="ghcr.io/axadrn/moin@sha256:$digest"
if ! docker pull "$image"; then
	echo "The image of $version does not download. Nothing changed." >&2
	exit 1
fi

# 5. Take the files of the site out of that exact image. The digest
# proves them. A release before v1.0.0-beta.47 has none there.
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

# 6. Keep the files of the running version in previous/.
rm -rf previous
mkdir previous
for file in $files version image; do
	if [ -f "$file" ]; then
		cp "$file" previous/
	fi
done

# If a step below fails: put the previous files back, start the previous
# version again, say so and stop.
roll_back() {
	echo "$1. $version is not live." >&2
	if [ ! -f previous/image ]; then
		echo "There is no previous version here to start again. Look at docker compose ps." >&2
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
		echo "The previous version, $(cat version), does not start either. Look at docker compose ps." >&2
	fi
	exit 1
}

# 7. Put the new files in place. mv, so this running script stays whole.
for file in $files version image; do
	mv "new/$file" .
done
chmod 755 update.sh restore-check.sh
rm -rf new
MOIN_IMAGE=$(cat image)
export MOIN_IMAGE

# 8. Download the other images of the compose files.
docker compose pull || roll_back "The images do not download"

# 9. A server without a database gets it back from its bucket. With a
# database, or an empty bucket, this does nothing.
docker compose run --rm --no-deps -T litestream restore -if-db-not-exists -if-replica-exists /data/cloud.db || roll_back "Litestream could not restore the database"

# 10. The new version checks the env vars, while the running site stays.
docker compose run --rm --no-deps -T cloud ./site preflight || roll_back "The preflight failed"

# 11. Start the new version. --wait returns once everything runs healthy,
# and gives up after two minutes.
docker compose up -d --remove-orphans --wait --wait-timeout 120 || roll_back "The new version does not start"

# 12. Check that the site answers.
curl -fsS -o /dev/null --retry 10 --retry-delay 3 --retry-all-errors http://127.0.0.1:8090/healthz || roll_back "The site does not answer"
echo "$version is live."

# 13. The daily restore check of the database: systemd starts
# restore-check.sh every day. These lines put its files in place.
cp restore-check.service restore-check.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now restore-check.timer
echo "The restore check runs every day."
