#!/usr/bin/env bash
# Prepares a clean clone for make run and make check, and ends with
# `app doctor --json`. Every step checks before it acts, so a second run
# changes nothing. Nothing prompts.
#
# Postgres: DATABASE_URL, MIGRATE_DATABASE_URL and BACKUP_DATABASE_URL, from
# the environment or .env, name the server, the database and the three roles.
# Unset, they are the dev roles of business/sdk/sqldb/names.go on
# PGHOST:PGPORT (default 127.0.0.1:5432). setup creates those roles and the
# database with the superuser in PGUSER and PGPASSWORD. When nothing answers
# on 127.0.0.1:5432, Docker Compose starts zarf/compose/compose.yaml.
#
# Exit codes: 0 ready, 1 a step failed, 3 a prerequisite is missing or
# doctor found a failed check.
set -euo pipefail
cd "$(dirname "$0")/.."

WEB=api/frontends/web
COMPOSE=(docker compose -f zarf/compose/compose.yaml)
GOLANGCI_LINT_VERSION="${GOLANGCI_LINT_VERSION:-v2.16.0}"
GOTOOLCHAIN="$(awk '$1 == "toolchain" {print $2}' go.mod)"
export GOTOOLCHAIN

# .env fills what the environment leaves unset, as make and bin/app read it.
if [ -f .env ]; then
  while IFS='=' read -r key value; do
    [[ "$key" =~ ^[A-Z_][A-Z0-9_]*$ ]] || continue
    [ -n "${!key+x}" ] || export "$key=$value"
  done < .env
fi

step() { printf '==> %s\n' "$*" >&2; }
missing() {
  printf 'setup: %s\n  fix: %s\n' "$1" "$2" >&2
  exit 3
}
has() { command -v "$1" >/dev/null 2>&1; }
tcp_open() { (exec 3<>"/dev/tcp/$1/$2") 2>/dev/null; }

step "Checking prerequisites"
has go || missing "go is not on PATH." "Install Go 1.21 or later from https://go.dev/dl/. It downloads $GOTOOLCHAIN by itself."
has jq || missing "jq is not on PATH." "Install jq: apt-get install jq, or brew install jq."
frontend=false
if [ -f "$WEB/package.json" ]; then
  frontend=true
  pnpm_version="$(jq -r '.packageManager | sub("^pnpm@"; "")' "$WEB/package.json")"
  has pnpm || missing "pnpm is not on PATH, and the web app needs it." \
    "npm install -g pnpm@$pnpm_version, or curl -fsSL https://get.pnpm.io/install.sh | sh -. pnpm then downloads the Node version that package.json names."
fi

# The dev database name lives in one place. Its roles are named after it,
# as on the server.
db="$(sed -nE 's/^const DevDatabase = "([a-z0-9_]+)"$/\1/p' business/sdk/sqldb/names.go)"
[ -n "$db" ] || { echo "setup: cannot read DevDatabase from business/sdk/sqldb/names.go" >&2; exit 1; }
url_re='^postgres(ql)?://([^:@/]+)(:[^@/]*)?@([^:/?]+)(:([0-9]+))?/([^?]+)(\?.*)?$'
if [ -z "${DATABASE_URL:-}" ]; then
  host="${PGHOST:-127.0.0.1}" port="${PGPORT:-5432}"
  export DATABASE_URL="postgres://${db}_app:${db}_app@$host:$port/$db?sslmode=disable"
  dev_urls=true
else
  [[ "$DATABASE_URL" =~ $url_re ]] ||
    missing "DATABASE_URL is not postgres://<role>:<password>@<host>:<port>/<database>." "Fix DATABASE_URL in .env or in the environment."
  host="${BASH_REMATCH[4]}" port="${BASH_REMATCH[6]:-5432}" db="${BASH_REMATCH[7]}"
  dev_urls=false
fi
# A missing owner or backup URL follows the server's naming on the same database.
query="${DATABASE_URL#*\?}"
[ "$query" != "$DATABASE_URL" ] || query="sslmode=disable"
: "${MIGRATE_DATABASE_URL:=postgres://${db}_owner:${db}_owner@$host:$port/$db?$query}"
: "${BACKUP_DATABASE_URL:=postgres://${db}_backup:${db}_backup@$host:$port/$db?$query}"
export MIGRATE_DATABASE_URL BACKUP_DATABASE_URL
[[ "$MIGRATE_DATABASE_URL" =~ $url_re ]] ||
  missing "MIGRATE_DATABASE_URL is not postgres://<role>:<password>@<host>:<port>/<database>." "Fix MIGRATE_DATABASE_URL in .env or in the environment."
if [ "${BASH_REMATCH[4]}:${BASH_REMATCH[6]:-5432}/${BASH_REMATCH[7]}" != "$host:$port/$db" ]; then
  missing "MIGRATE_DATABASE_URL names ${BASH_REMATCH[4]}:${BASH_REMATCH[6]:-5432}/${BASH_REMATCH[7]}, but DATABASE_URL names $host:$port/$db." \
    "Point both URLs at one database."
fi
export PGHOST="$host" PGPORT="$port" PGUSER="${PGUSER:-postgres}" PGPASSWORD="${PGPASSWORD:-postgres}"

db_mode=external
if ! tcp_open "$PGHOST" "$PGPORT"; then
  if [ "$PGHOST:$PGPORT" != "127.0.0.1:5432" ] && [ "$PGHOST:$PGPORT" != "localhost:5432" ]; then
    missing "No Postgres answers on $PGHOST:$PGPORT, the server that DATABASE_URL names." \
      "Start Postgres 16 or later there, or change DATABASE_URL and MIGRATE_DATABASE_URL in .env."
  fi
  db_mode=compose
  { has docker && docker compose version >/dev/null 2>&1; } ||
    missing "No Postgres answers on $PGHOST:$PGPORT, and Docker Compose is not available." \
      "Install Docker with the compose plugin, or start Postgres 16 or later and set DATABASE_URL and MIGRATE_DATABASE_URL in .env."
elif ! has psql; then
  missing "Postgres answers on $PGHOST:$PGPORT, but psql is not on PATH." "Install the Postgres client: apt-get install postgresql-client, or brew install libpq."
fi

# Roles first: a wrong superuser or URL stops setup before the slow steps.
case "$db_mode" in
  compose)
    step "Starting Postgres with Docker Compose"
    "${COMPOSE[@]}" up -d --wait db
    step "Creating database $db and its roles in the compose Postgres"
    "${COMPOSE[@]}" exec -T -e PGUSER=postgres -e DATABASE_URL -e MIGRATE_DATABASE_URL -e BACKUP_DATABASE_URL \
      db bash -s <scripts/pg-init-app-role.sh
    ;;
  external)
    step "Creating database $db and its roles on $PGHOST:$PGPORT (sets the passwords from the URLs)"
    scripts/pg-init-app-role.sh ||
      missing "Cannot create database $db and its roles on $PGHOST:$PGPORT as $PGUSER." \
        "Set PGUSER and PGPASSWORD to a superuser of that server, or create the roles of DATABASE_URL, MIGRATE_DATABASE_URL and BACKUP_DATABASE_URL yourself."
    ;;
esac
if ! $dev_urls || [ "$PGHOST:$PGPORT" != "127.0.0.1:5432" ]; then
  step "Using $host:$port/$db. Keep DATABASE_URL and MIGRATE_DATABASE_URL in .env so make and bin/app use it too."
fi

step "Downloading Go modules and pinned tools"
go mod download
go -C tools/antislop mod download
go tool -n govulncheck >/dev/null
go tool -n oasdiff >/dev/null
gobin="$(go env GOPATH)/bin"
lint_version="$("$gobin/golangci-lint" version 2>/dev/null || true)"
if [[ "$lint_version" != *"version ${GOLANGCI_LINT_VERSION#v} "* ]]; then
  step "Installing golangci-lint $GOLANGCI_LINT_VERSION into $gobin"
  go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$GOLANGCI_LINT_VERSION"
fi

if $frontend; then
  step "Installing the web dependencies and building the web app"
  pnpm --dir "$WEB" install --frozen-lockfile
  pnpm --dir "$WEB" build
fi

# The pre-push hook runs make check, as CI does. A hooks path that you set
# yourself stays.
if git rev-parse --is-inside-work-tree >/dev/null 2>&1 && [ -z "$(git config --get core.hooksPath || true)" ]; then
  step "Turning on the pre-push hook in .githooks"
  git config core.hooksPath .githooks
fi

step "Building bin/app"
go build -o bin/app ./api/services/app

step "Migrating and seeding"
bin/app migrate
bin/app seed

step "Running app doctor"
bin/app doctor --json
