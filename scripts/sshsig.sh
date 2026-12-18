#!/bin/sh
set -eu
file=$1
key=$(cat)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$key" | openssl pkey -pubout -outform DER | tail -c 32 > "$tmp/public"

{
	printf 'SSHSIG\000\000\000\014moin-release\000\000\000\000\000\000\000\006sha512\000\000\000\100'
	openssl dgst -sha512 -binary "$file"
} > "$tmp/signed"
printf '%s\n' "$key" | openssl pkeyutl -sign -rawin -inkey /dev/stdin -in "$tmp/signed" -out "$tmp/signature"

{
	printf 'SSHSIG\000\000\000\001'
	printf '\000\000\000\063\000\000\000\013ssh-ed25519\000\000\000\040'
	cat "$tmp/public"
	printf '\000\000\000\014moin-release\000\000\000\000\000\000\000\006sha512'
	printf '\000\000\000\123\000\000\000\013ssh-ed25519\000\000\000\100'
	cat "$tmp/signature"
} > "$tmp/blob"
echo "-----BEGIN SSH SIGNATURE-----"
openssl base64 -in "$tmp/blob"
echo "-----END SSH SIGNATURE-----"
