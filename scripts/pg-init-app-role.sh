#!/usr/bin/env bash
# Creates or updates the app database and its three roles on a development
# Postgres, with the attributes and grants that Slipway's
# scripts/app-database.sh gives them on a server. scripts/setup.sh and CI run
# it. Every statement checks first, so a second run changes only the
# passwords, which it sets from the URLs.
#
#   MIGRATE_DATABASE_URL  owner role: owns the database and the schema, runs migrations
#   DATABASE_URL          app role: SELECT, INSERT, UPDATE, DELETE only, no BYPASSRLS
#   BACKUP_DATABASE_URL   backup role: SELECT only, BYPASSRLS, for pg_dump (optional)
#
# The three URLs must name one database. On a server the roles are
# <db>_owner, <db>_app and <db>_backup. Two server rules stay out of a
# development cluster, which other projects and parallel tests share:
# connection limits per role, and the REVOKE CONNECT on every other database.
#
# psql logs in as the superuser in PGUSER (or POSTGRES_USER inside the Postgres
# image), with PGHOST, PGPORT and PGPASSWORD, or over the local socket.
set -euo pipefail

die() { echo "pg-init-app-role: $*" >&2; exit 1; }

# parse NAME: prints "role password dbname" of the URL in $NAME.
parse() {
  local name="$1" url="${!1:-}"
  [ -n "$url" ] || die "$name is empty."
  local re='^postgres(ql)?://([A-Za-z0-9_]+):([A-Za-z0-9._~-]+)@[^/]+/([A-Za-z0-9_]+)(\?.*)?$'
  [[ "$url" =~ $re ]] || die "$name is not postgres://<role>:<password>@<host>:<port>/<db>, with a password of A-Z, a-z, 0-9, dot, dash, underscore or tilde."
  printf '%s %s %s\n' "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "${BASH_REMATCH[4]}"
}

read -r owner owner_pw db < <(parse MIGRATE_DATABASE_URL)
read -r app app_pw app_db < <(parse DATABASE_URL)
[ "$app_db" = "$db" ] || die "DATABASE_URL names the database $app_db, but MIGRATE_DATABASE_URL names $db."
[ "$app" != "$owner" ] || die "DATABASE_URL and MIGRATE_DATABASE_URL log in as the same role $app. The app role must not own the schema."
backup="" backup_pw=""
if [ -n "${BACKUP_DATABASE_URL:-}" ]; then
  read -r backup backup_pw backup_db < <(parse BACKUP_DATABASE_URL)
  [ "$backup_db" = "$db" ] || die "BACKUP_DATABASE_URL names the database $backup_db, but MIGRATE_DATABASE_URL names $db."
fi

superuser="${PGUSER:-${POSTGRES_USER:-postgres}}"
psql_as() { psql -X -q -v ON_ERROR_STOP=1 --username "$superuser" "$@"; }

psql_as --dbname postgres -v db="$db" -v owner="$owner" -v app="$app" -v backup="$backup" \
  -v owner_pw="$owner_pw" -v app_pw="$app_pw" -v backup_pw="$backup_pw" <<'SQL'
SET client_min_messages = warning;
-- On a server, pg_hba.conf admits a role only to the database of its group role.
SELECT format('CREATE ROLE %I NOLOGIN', :'db')
  WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'db') \gexec
SELECT format('CREATE ROLE %I', r) FROM unnest(ARRAY[:'owner', :'app', NULLIF(:'backup', '')]) AS r
  WHERE r IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) \gexec
ALTER ROLE :"db" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
ALTER ROLE :"owner" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'owner_pw';
-- Row-level security binds this role, and it owns nothing, so it cannot turn it off.
ALTER ROLE :"app" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT PASSWORD :'app_pw';
GRANT :"db" TO :"owner", :"app" WITH INHERIT FALSE, SET FALSE;
SELECT format('CREATE DATABASE %I OWNER %I', :'db', :'owner')
  WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'db') \gexec
ALTER DATABASE :"db" OWNER TO :"owner";
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"db" TO :"owner", :"app";
SQL

psql_as --dbname "$db" -v owner="$owner" -v app="$app" <<'SQL'
SET client_min_messages = warning;
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT USAGE ON SCHEMAS TO :"app";
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO :"app";
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT USAGE, SELECT ON SEQUENCES TO :"app";
SELECT format('GRANT USAGE ON SCHEMA %I TO %I', nspname, :'app'),
       format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA %I TO %I', nspname, :'app'),
       format('GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA %I TO %I', nspname, :'app')
  FROM pg_namespace
  WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema' \gexec
SQL

[ -n "$backup" ] || exit 0

psql_as --dbname postgres -v db="$db" -v backup="$backup" -v backup_pw="$backup_pw" <<'SQL'
SET client_min_messages = warning;
-- pg_dump refuses a table with row-level security unless the role bypasses it.
-- The role can only read, because it holds SELECT and nothing else.
ALTER ROLE :"backup" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION BYPASSRLS NOINHERIT PASSWORD :'backup_pw';
ALTER ROLE :"backup" SET default_transaction_read_only = on;
GRANT :"db" TO :"backup" WITH INHERIT FALSE, SET FALSE;
GRANT CONNECT ON DATABASE :"db" TO :"backup";
SQL

psql_as --dbname "$db" -v owner="$owner" -v backup="$backup" <<'SQL'
SET client_min_messages = warning;
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT USAGE ON SCHEMAS TO :"backup";
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT SELECT ON TABLES TO :"backup";
ALTER DEFAULT PRIVILEGES FOR ROLE :"owner" GRANT SELECT ON SEQUENCES TO :"backup";
SELECT format('GRANT USAGE ON SCHEMA %I TO %I', nspname, :'backup'),
       format('GRANT SELECT ON ALL TABLES IN SCHEMA %I TO %I', nspname, :'backup'),
       format('GRANT SELECT ON ALL SEQUENCES IN SCHEMA %I TO %I', nspname, :'backup')
  FROM pg_namespace
  WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema' \gexec
SQL
