#!/usr/bin/env bash
set -uo pipefail

if [ -z "${TARGET:-}" ]; then
    repo=$(cd "$(dirname "$0")/../.." && pwd)
    if [ -z "${SERVERS:-}" ]; then
        exec "$repo/scripts/test-servers.sh" 2 "$repo/scripts/e2e/starters.sh"
    fi
    read -r target computer <<<"$SERVERS"
    SSH_OPTIONS=${SSH_OPTIONS:-'-o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR'}
    on() {
        local host=$1
        shift
        ssh $SSH_OPTIONS "root@$host" "$@"
    }
    set -e
    arch=$(on "$computer" dpkg --print-architecture)
    echo "Building moin for linux/$arch, for the computer"
    binary=$(mktemp "${TMPDIR:-/tmp}/moin-starters.XXXXXX")
    trap 'rm -f "$binary"' EXIT
    (cd "$repo" && GOOS=linux GOARCH=$arch go build -o "$binary" ./cmd/moin)
    on "$computer" 'cat > /usr/local/bin/moin && chmod 755 /usr/local/bin/moin' <"$binary"
    go_version=$(curl -fsSL --retry 3 --retry-delay 2 'https://go.dev/VERSION?m=text' | head -n 1)
    echo "Installing $go_version for linux/$arch on the computer"
    curl -fsSL --retry 3 --retry-delay 2 "https://dl.google.com/go/$go_version.linux-$arch.tar.gz" | on "$computer" 'tar -C /usr/local -xzf -'
    on "$computer" "ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/id_ed25519 && cat ~/.ssh/id_ed25519.pub" | on "$target" 'cat >> ~/.ssh/authorized_keys'
    on "$computer" 'cat > starters.sh' <"$repo/scripts/e2e/starters.sh"
    set +e
    on "$computer" "TARGET=$target bash starters.sh"
    exit
fi

started=$(date +%s)
elapsed() { local s=$(($(date +%s) - started)); printf '%dm%02ds' $((s / 60)) $((s % 60)); }
step() { echo; echo "$* ($(elapsed))"; }
pass() { echo "  ✓ $1"; }

fail() {
    echo "  ✗ $1"
    shift
    [ $# -gt 0 ] && printf '%s\n' "$@" | tail -25 | sed 's/^/      /'
    if [ -n "${app:-}" ]; then
        echo "      The app's last log lines:"
        moin app logs --app "$app" --server "$server" --tail 25 2>&1 | sed 's/^/      /'
    fi
    exit 1
}

moin() { timeout 1800 /usr/local/bin/moin "$@"; }

expect() {
    local what=$1 pattern=$2 out
    shift 2
    if ! out=$("$@" 2>&1); then
        fail "$what" "\`$*\` failed:" "$out"
    fi
    grep -qE -- "$pattern" <<<"$out" || fail "$what" "\`$*\` printed no /$pattern/:" "$out"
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

json() { python3 -c "import json, sys; d = json.load(sys.stdin); print($1)"; }

commit() { git add -A && git commit -qm "$1"; }

quiet() { "$@" >>"$work/${app:-computer}.log" 2>&1 || fail "$*" "$(tail -25 "$work/${app:-computer}.log")"; }

work=$HOME/e2e
mkdir -p "$work"
cd "$work" || exit 1
exec </dev/null
export DEBIAN_FRONTEND=noninteractive
export PATH=/usr/local/go/bin:$HOME/go/bin:$HOME/.config/composer/vendor/bin:$PATH

step "Your computer: git, Ruby, PHP and Python from Ubuntu, Node and Go from their own installers, then Rails and Laravel"
quiet apt-get update
quiet apt-get install -y git curl unzip build-essential libssl-dev libyaml-dev zlib1g-dev ruby-full ruby-bundler php-cli php-curl php-mbstring php-xml php-zip php-sqlite3 composer python3-venv
quiet curl -fsSLo nodesource_setup.sh https://deb.nodesource.com/setup_24.x
quiet bash nodesource_setup.sh
quiet apt-get install -y nodejs
if ! command -v go >/dev/null 2>&1; then
    go_version=$(curl -fsSL --retry 3 --retry-delay 2 'https://go.dev/VERSION?m=text' | head -n 1)
    quiet curl -fsSLo go.tar.gz --retry 3 --retry-delay 2 "https://dl.google.com/go/$go_version.linux-$(dpkg --print-architecture).tar.gz"
    quiet tar -C /usr/local -xzf go.tar.gz
fi
quiet gem install rails
quiet composer global require laravel/installer
for tool in "git --version" "ruby -v" "rails -v" "php -v" "composer --version" "laravel --version" "python3 --version" "node -v" "go version"; do
    out=$($tool 2>/dev/null) || fail "$tool" "$($tool 2>&1)"
    pass "$(head -n 1 <<<"$out")"
done
git config --global user.name ada
git config --global user.email ada@example.com

server=prod
step "Your server: moin server add root@$TARGET --name $server, with a bucket of its own"
ssh-keyscan -t ed25519 "$TARGET" >>~/.ssh/known_hosts 2>/dev/null || fail "scan SSH host key of $TARGET"
expect "moin server add root@$TARGET --name $server" "$server runs moin now" moin server add "root@$TARGET" --name "$server" --yes
ssh "root@$TARGET" 'mkdir -p /root/s3 && cat > /root/s3/s3.json' <<<'{"identities":[{"name":"moin","credentials":[{"accessKey":"e2e-access","secretKey":"e2e-bucket-secret"}],"actions":["Admin","Read","Write","List","Tagging"]}]}' || fail "write s3.json on $server"
ssh "root@$TARGET" 'docker run -d --name bucket -p 8333:8333 -v /root/s3:/etc/s3 chrislusf/seaweedfs server -s3 -s3.config=/etc/s3/s3.json' >/dev/null 2>&1 || fail "start a bucket on $server"
bucket_ready=0
for _ in $(seq 40); do
    if ssh "root@$TARGET" 'echo s3.bucket.create -name backups | docker exec -i bucket weed shell >/dev/null 2>&1; echo s3.bucket.list | docker exec -i bucket weed shell 2>/dev/null' | grep -q backups; then
        bucket_ready=1
        break
    fi
    sleep 3
done
[ "$bucket_ready" = 1 ] || fail "SeaweedFS bucket backups not ready on $server"
expect "moin backup set --server $server --bucket backups" "$server backs up to backups" sh -c "echo e2e-bucket-secret | moin backup set --server $server --endpoint http://$TARGET:8333 --bucket backups --access-key e2e-access"

run=$(date +%j%H%M)

deploy() {
    local out
    out=$(moin app deploy --app "$app" --server "$server" 2>&1) || fail "moin app deploy --app $app --server $server" "$out"
    grep -qE "$app v[0-9]+ is live" <<<"$out" || fail "moin app deploy --app $app --server $server" "$out"
    url=$(grep -E "$app v[0-9]+ is live" <<<"$out" | grep -oE 'https://[^ ]+')
    pass "moin app deploy --app $app --server $server: $url"
}

found() {
    eventually 120 "moin finds $1 by itself" "\"$1\"" moin backup --app "$app" --server "$server" --json
}

ask() { moin app sql "$@" --app "$app" --server "$server" --json | json 'd["rows"][0][0]'; }

keeps() {
    local db=$1 write=$2 read=$3 backup
    expect "a row goes into $db" "1 row changed" moin app sql "$write" --db "$db" --write --yes --app "$app" --server "$server"
    backup=$(moin backup add --app "$app" --server "$server" --json 2>/dev/null | json 'd[0]["backup"]')
    [ -n "$backup" ] || fail "moin backup add --app $app made a backup"
    expect "moin backup add --app $app: the backup $backup lies in the bucket" "$backup" moin backup --app "$app" --server "$server"
    git commit -q --allow-empty -m v2
    deploy
    local got
    got=$(ask "$read" --db "$db") || fail "query $db after next deploy"
    [ "$got" = 1 ] || fail "the row is still there after the next deploy" "$got"
    pass "the row is still there after the next deploy"
}

done_with() {
    moin app rm --app "$app" --server "$server" --yes >/dev/null 2>&1
    cd "$work" || exit 1
}

rails_starter() {
    app=rails-$run
    quiet rails new "$app"
    cd "$app" || exit 1
    quiet bundle remove kamal
    cat >compose.yml <<'EOF'
services:
  web:
    build: .
    expose: ["80"]
    environment:
      RAILS_MASTER_KEY: ${RAILS_MASTER_KEY}
    volumes:
      - ./data:/rails/storage
EOF
    commit "Deploy with moin"
    expect "moin env set RAILS_MASTER_KEY < config/master.key" "RAILS_MASTER_KEY" moin env set RAILS_MASTER_KEY --app "$app" --server "$server" <config/master.key
    deploy
    eventually 180 "/up answers green" "green" get -f "$url/up"
    for db in production production_cache production_queue production_cable; do
        found "/rails/storage/$db.sqlite3"
    done
    keeps /rails/storage/production.sqlite3 "CREATE TABLE e2e_marks (n INTEGER); INSERT INTO e2e_marks VALUES (1)" "SELECT count(*) FROM e2e_marks"
    done_with
}

laravel_starter() {
    app=laravel-$run
    quiet laravel new "$app" --database=sqlite --git --no-boost --no-node --phpunit --no-interaction
    cd "$app" || exit 1
    sed -i "s|^        //$|        \$middleware->trustProxies(at: '*');|" bootstrap/app.php
    grep -q "trustProxies(at: '\*')" bootstrap/app.php || fail "trustProxies goes into bootstrap/app.php" "$(cat bootstrap/app.php)"
    quiet composer require "php:^$(php -r 'echo PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION;')"
    commit "Deploy with moin"
    expect "moin env set APP_KEY from php artisan key:generate --show" "APP_KEY" sh -c "php artisan key:generate --show | moin env set APP_KEY --app $app --server $server"
    expect "moin env set DB_DATABASE" "DB_DATABASE" sh -c "echo /data/database.sqlite | moin env set DB_DATABASE --app $app --server $server"
    deploy
    eventually 180 "the welcome page answers" "Laravel" get -f "$url/"
    expect "its assets load over https://" 'https://[^"]*/build/assets/' get -f "$url/"
    local page
    page=$(get -f "$url/") || fail "fetch $url/ to check asset URLs"
    grep -qE '(href|src)="http://' <<<"$page" && fail "no asset over http://" "$(grep -oE '(href|src)="http://[^"]*' <<<"$page" | head -5)"
    pass "no asset over http://"
    found /data/database.sqlite
    keeps /data/database.sqlite "CREATE TABLE e2e_marks (n INTEGER); INSERT INTO e2e_marks VALUES (1)" "SELECT count(*) FROM e2e_marks"
    done_with
}

django_starter() {
    app=django-$run
    mkdir "$app" && cd "$app" || exit 1
    quiet python3 -m venv .venv
    quiet .venv/bin/python -m pip install django gunicorn
    quiet .venv/bin/django-admin startproject mysite .
    .venv/bin/python -m pip freeze >requirements.txt
    printf '.venv/\ndb.sqlite3\n' >.gitignore
    git init -q
    cat >>mysite/settings.py <<'EOF'

import os

if "DATA_DIR" in os.environ:
    DEBUG = False
    SECRET_KEY = os.environ["SECRET_KEY"]
    ALLOWED_HOSTS = ["*"]
    SECURE_PROXY_SSL_HEADER = ("HTTP_X_FORWARDED_PROTO", "https")
    DATABASES["default"]["NAME"] = Path(os.environ["DATA_DIR"]) / "db.sqlite3"
EOF
    commit "Deploy with moin"
    expect "moin env set SECRET_KEY" "SECRET_KEY" sh -c ".venv/bin/python -c 'import secrets; print(secrets.token_urlsafe(50))' | moin env set SECRET_KEY --app $app --server $server"
    deploy
    eventually 180 "the admin's login answers" "csrfmiddlewaretoken" get -f -c "$work/$app.jar" "$url/admin/login/"
    local token code
    token=$(get -b "$work/$app.jar" -c "$work/$app.jar" "$url/admin/login/" | grep -oE 'name="csrfmiddlewaretoken" value="[^"]+"' | cut -d'"' -f4) || fail "read Django CSRF token"
    [ -n "$token" ] || fail "read Django CSRF token"
    code=$(get -o /dev/null -w '%{http_code}' -b "$work/$app.jar" -H "Origin: $url" -H "Referer: $url/admin/login/" --data "csrfmiddlewaretoken=$token&username=ada&password=wrong&next=/admin/" "$url/admin/login/") || fail "POST Django admin login"
    [ "$code" = 200 ] || fail "a form posts over HTTPS: the admin's login takes it" "POST /admin/login/ answered $code"
    pass "a form posts over HTTPS: the admin's login takes it"
    found /data/db.sqlite3
    keeps /data/db.sqlite3 "CREATE TABLE e2e_marks (n INTEGER); INSERT INTO e2e_marks VALUES (1)" "SELECT count(*) FROM e2e_marks"
    done_with
}

sveltekit_starter() {
    app=sveltekit-$run
    quiet npx -y sv@latest create "$app" --template minimal --types ts --no-add-ons --install npm
    cd "$app" || exit 1
    quiet npx -y sv@latest add drizzle="database:sqlite+client:better-sqlite3" --install npm
    git init -q
    quiet npm run db:generate
    quiet npm pkg set scripts.start="drizzle-kit migrate && node build"
    commit "Deploy with moin"
    git ls-files drizzle | grep -q '\.sql$' || fail "npm run db:generate wrote a migration into git"
    pass "npm run db:generate wrote a migration into git"
    expect "moin env set DATABASE_URL" "DATABASE_URL" sh -c "echo /data/local.db | moin env set DATABASE_URL --app $app --server $server"
    expect "moin env set PROTOCOL_HEADER" "PROTOCOL_HEADER" sh -c "echo x-forwarded-proto | moin env set PROTOCOL_HEADER --app $app --server $server"
    expect "moin env set HOST_HEADER" "HOST_HEADER" sh -c "echo x-forwarded-host | moin env set HOST_HEADER --app $app --server $server"
    deploy
    eventually 180 "the app answers" "<html" get -f "$url/"
    local code
    code=$(get -o /dev/null -w '%{http_code}' -H "Origin: $url" -H 'Content-Type: application/x-www-form-urlencoded' --data e2e=1 "$url/") || fail "POST $url/ failed"
    [ -n "$code" ] && [ "$code" != 000 ] && [ "$code" != 403 ] || fail "a form posts from its own page: no 403" "POST / answered ${code:-empty}"
    pass "a form posts from its own page: no 403 ($code)"
    found /data/local.db
    keeps /data/local.db "INSERT INTO task (id, title) VALUES ('e2e', 'kept')" "SELECT count(*) FROM task"
    done_with
}

goilerplate_starter() {
    app=goilerplate-$run
    quiet go install github.com/axadrn/goilerplate/v4/cmd/goilerplate@latest
    quiet goilerplate new --module example.com/my-app --framework htmx --database sqlite --payment stripe "$app"
    cd "$app" || exit 1
    sed -e 's|^APP_ENV=.*|APP_ENV=production|' \
        -e "s|^APP_URL=.*|APP_URL=https://$app.example.com|" \
        -e 's|^SMTP_HOST=.*|SMTP_HOST=smtp.example.com|' \
        -e 's|^STRIPE_SECRET_KEY=.*|STRIPE_SECRET_KEY=sk_test_e2e|' \
        -e 's|^STRIPE_WEBHOOK_SECRET=.*|STRIPE_WEBHOOK_SECRET=whsec_e2e|' \
        -e 's|^\(STRIPE_PRICE_ID_[A-Z_]*\)=.*|\1=price_e2e|' \
        .env.example >.env.production.local
    local status_out
    status_out=$(git status --porcelain) || fail "check git status in $app"
    [ -z "$status_out" ] || fail "git ignores .env.production.local" "$status_out"
    pass "git ignores .env.production.local"
    expect "moin env set --file .env.production.local" "APP_URL" moin env set --file .env.production.local --app "$app" --server "$server" --yes
    deploy
    eventually 180 "/healthz answers" "^204$" get -o /dev/null -w '%{http_code}' "$url/healthz"
    found /app/data/app.db
    keeps /app/data/app.db "CREATE TABLE e2e_marks (n INTEGER); INSERT INTO e2e_marks VALUES (1)" "SELECT count(*) FROM e2e_marks"
    done_with
}

nextjs_starter() {
    app=nextjs-$run
    quiet npx -y create-next-app@latest "$app" --yes
    cd "$app" || exit 1
    git log -1 >/dev/null 2>&1 || fail "create-next-app made the first commit"
    deploy
    eventually 180 "the app answers" "Next.js|next" get -f "$url/"
    done_with
}

astro_starter() {
    app=astro-$run
    quiet npm create astro@latest "$app" -- --template minimal --install --git --yes
    cd "$app" || exit 1
    git log -1 >/dev/null 2>&1 || fail "npm create astro made the first commit"
    deploy
    eventually 180 "the site answers" "Astro" get -f "$url/"
    done_with
}

passed=() failed=()
starter() {
    local name=$1 guide=$2
    step "$name: site/content/docs/guides/$guide on $server"
    if ("${name,,}_starter"); then
        passed+=("$name")
    else
        echo "  The guide to fix: site/content/docs/guides/$guide"
        failed+=("$name")
    fi
}

starter Rails deploy-rails-sqlite.md
starter Laravel deploy-laravel-sqlite.md
starter Django deploy-django-sqlite.md
starter SvelteKit deploy-sveltekit-sqlite.md
starter Goilerplate deploy-goilerplate-go.md
starter Nextjs deploy-nextjs.md
starter Astro deploy-astro.md

echo
echo "Starters passed: ${passed[*]:-none}. Failed: ${failed[*]:-none}. ($(elapsed))"
[ ${#failed[@]} -eq 0 ]
