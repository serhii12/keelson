#!/usr/bin/env bash
# Turns a copy of this template into your own service. It rewrites the Go
# module path, the image name, the GHCR owner, the Kamal service name, the
# code owner and the README badges, then runs go mod tidy, make setup and
# make check. make setup changes nothing that is already in place.
# LICENSE and NOTICE keep the template's attribution, as Apache-2.0 asks.
#
#   scripts/init.sh <owner>/<name>            rewrite, then check
#   scripts/init.sh <owner>/<name> --dry-run  list the changes, change nothing
set -euo pipefail
cd "$(dirname "$0")/.."

usage() {
  echo "usage: scripts/init.sh <owner>/<name> [--dry-run]" >&2
  echo "  owner: your GitHub user or organization; name: lowercase letters, digits and dashes" >&2
  exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
target="$1"
dry=false
if [ $# -eq 2 ]; then
  [ "$2" = "--dry-run" ] || usage
  dry=true
fi
owner="${target%%/*}"
name="${target#*/}"
[[ "$target" == */* && "$owner" =~ ^[A-Za-z0-9][A-Za-z0-9-]*$ && "$name" =~ ^[a-z0-9][a-z0-9-]*$ ]] || usage

# The template ships a neutral module path and an <owner> placeholder.
# <owner>/slipway is not touched here: pin-slipway.sh --repo fills it in.
old_module="example.com/keelson"
new_module="github.com/$owner/$name"
old_owner="<owner>"
old_name="keelson"
image_owner="$(tr '[:upper:]' '[:lower:]' <<<"$owner")"

if [ "$old_module" = "$new_module" ]; then
  echo "init: the module is already $new_module."
  exit 0
fi

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  files() { git ls-files --cached --others --exclude-standard; }
else
  files() { find . -type f -not -path './.git/*' -not -path '*/node_modules/*' | sed 's|^\./||'; }
fi

# Each rule is: a file pattern for grep -E, then a perl substitution.
rules=(
  '.*' "s#\\Q$old_module\\E#$new_module#g"
  '^config/deploy\.yml$' "s#^image: \\Q$old_owner\\E/$old_name\$#image: $image_owner/$name#; s#^(  username: )\\Q$old_owner\\E\$#\${1}$owner#; s#\\b$old_name\\b#$name#g"
  '.*' "s#ghcr\\.io/\\Q$old_owner\\E/$old_name\\b#ghcr.io/$image_owner/$name#g; s#\\Q$old_owner\\E(\\@<owner id>)?/$old_name\\b#$owner\${1}/$name#g; s#(repo:)\\Q$old_owner\\E\\@#\${1}$owner\\@#g; s#https://github\\.com/\\Q$old_owner\\E\\b(?!/)#https://github.com/$owner#g"
  '^\.github/workflows/(deploy|rollback|restore-drill)\.yml$' "s#^(      app: )$old_name\$#\${1}$name#"
  '^\.github/CODEOWNERS$' "s#^(\\*\\s+)\\@\\S+#\${1}\\@$owner#"
  '^Makefile$' "s#^IMAGE \\?= $old_name:dev\$#IMAGE ?= $name:dev#"
  '^zarf/compose/compose\.yaml$' "s#^name: $old_name\$#name: $name#"
)

mapfile -t all < <(files | grep -vE '^(LICENSE|NOTICE)$' | grep -vE '(^|/)node_modules/|(^|/)dist/|\.(png|jpg|ico|woff2?)$')
changed=()
for ((i = 0; i < ${#rules[@]}; i += 2)); do
  pattern="${rules[i]}"
  expr="${rules[i + 1]}"
  while IFS= read -r f; do
    [ -f "$f" ] || continue
    if ! perl -ne 'my $o = $_; '"$expr"'; $hit = 1 if $_ ne $o; END { exit($hit ? 0 : 1) }' "$f"; then
      continue
    fi
    changed+=("$f")
    if $dry; then
      F="$f" perl -ne 'my $o = $_; '"$expr"'; print "  $ENV{F}: $o  => $_" if $_ ne $o' "$f"
    else
      perl -pi -e "$expr" "$f"
    fi
  done < <(printf '%s\n' "${all[@]}" | grep -E "$pattern")
done

count="$(printf '%s\n' "${changed[@]}" | sort -u | grep -c . || true)"
if $dry; then
  echo "init: would change $count file(s), then run go mod tidy, make setup and make check."
  exit 0
fi

go mod tidy
go -C tools/antislop mod tidy
echo "init: rewrote $count file(s) for $new_module. Running make setup and make check."
make setup
make check
