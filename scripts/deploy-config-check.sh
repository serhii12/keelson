#!/usr/bin/env bash
# Compares the env that config/deploy.yml gives the app with the Config
# struct in api/services/app/config.go. It fails when:
#   - deploy.yml sets a name that the app does not read, for example after a
#     rename, unless the name is in not_config below with a reason;
#   - the clear values, with a strong placeholder for each secret, fail the
#     app's own production validation (the config check of app doctor).
# Needs go, jq and ruby. Ruby is Kamal's runtime, and it reads the YAML.
set -euo pipefail
cd "$(dirname "$0")/.."

# Names that Kamal passes but Config does not read, with the reader.
declare -A not_config=(
  [GOMEMLIMIT]="the Go runtime"
)

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
go build -o "$work/app" ./api/services/app

"$work/app" help --json | jq -r '.env[].name' | sort -u >"$work/settings"

# Top-level env plus any role env. A secret may be NAME or NAME:SOURCE.
ruby -rjson -ryaml -e '
  c = YAML.load_file("config/deploy.yml")
  envs = [c["env"]] + (c["servers"] || {}).values.select { |r| r.is_a?(Hash) }.map { |r| r["env"] }
  clear, secret = {}, []
  envs.compact.each do |e|
    clear.merge!((e["clear"] || {}).transform_values(&:to_s))
    secret.concat((e["secret"] || []).map { |s| s.split(":").first })
  end
  puts JSON.dump({ "clear" => clear, "secret" => secret.uniq })
' >"$work/deploy.json"

fail=0
while read -r name; do
  if [ -n "${not_config[$name]:-}" ]; then
    continue
  fi
  if ! grep -qxF "$name" "$work/settings"; then
    echo "config/deploy.yml sets $name, but the app reads no such setting. Rename it, or add it to not_config in $0 with its reader." >&2
    fail=1
  fi
done < <(jq -r '(.clear | keys[]), .secret[]' "$work/deploy.json")

rand() { od -An -tx1 -N"$1" /dev/urandom | tr -d ' \n'; }
args=(PATH="$PATH" HOME="${HOME:-/tmp}" GIT_SHA="$(rand 20)")
while IFS=$'\t' read -r name value; do
  args+=("$name=$value")
done < <(jq -r '.clear | to_entries[] | [.key, .value] | @tsv' "$work/deploy.json")
while read -r name; do
  case "$name" in
    *DATABASE_URL) value="postgres://ci_role_$(rand 4):$(rand 16)@platform-db:5432/ci?sslmode=require" ;;
    APP_KEY) value="$(rand 32)" ;;
    *) value="ci-placeholder-$(rand 16)" ;;
  esac
  args+=("$name=$value")
done < <(jq -r '.secret[]' "$work/deploy.json")

# doctor exits 3 when any check fails. Only the config check matters here:
# the database and the identity provider are not reachable from CI.
config="$(cd "$work" && env -i "${args[@]}" ./app doctor --json 2>/dev/null | jq -c '.checks[] | select(.name == "config")' || true)"
if [ "$(jq -r .status <<<"$config" 2>/dev/null)" != ok ]; then
  echo "config/deploy.yml fails the production validation of the app: $(jq -r '.message // "no config check in the doctor output"' <<<"${config:-null}")" >&2
  fail=1
fi

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "config/deploy.yml: every env name is a setting, and the production config validates."
