#!/usr/bin/env bash
# Usage: pin-slipway.sh [--write] [--repo OWNER/REPO] [--url GIT_URL] [--no-image-check] REF [DIR]
#
# Pins a service repo or an infra repo to one Slipway commit.
#   REF   a tag, a branch or a full commit SHA of the Slipway repo.
#   DIR   the repo to change (default: the current folder).
#
# It resolves REF to a full SHA with git ls-remote, then rewrites:
#   uses: <owner>/slipway/.github/workflows/X.yml@<full-sha>   (or an older SHA)
#   ghcr.io/<owner>/slipway-backup:<sha>                         (tag plus digest)
#   git::https://github.com/<owner>/slipway.git//infra/...?ref=<full-sha>
# It checks that the backup image exists for that SHA and, when gh is
# installed, that its provenance verifies. --no-image-check skips both.
# It prints a diff and changes nothing unless you pass --write.
set -euo pipefail

usage() { sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-2}"; }

write=false
check_image=true
repo=""
url=""
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    --write) write=true ;;
    --no-image-check) check_image=false ;;
    --repo) repo="${2:?--repo needs OWNER/REPO}"; shift ;;
    --url) url="${2:?--url needs a git URL}"; shift ;;
    -h|--help) usage 0 ;;
    -*) echo "Unknown flag: $1" >&2; usage ;;
    *) args+=("$1") ;;
  esac
  shift
done
[ "${#args[@]}" -ge 1 ] && [ "${#args[@]}" -le 2 ] || usage
ref="${args[0]}"
dir="${args[1]:-.}"
[ -d "$dir" ] || { echo "No such folder: $dir" >&2; exit 2; }

mapfile -t files < <(
  find "$dir" \( -name .git -o -name .terraform -o -name node_modules \) -prune -o -type f \
    \( -path '*/.github/workflows/*.yml' -o -path '*/.github/workflows/*.yaml' \
       -o -path '*/config/deploy*.yml' -o -name '*.tf' \) -print | sort
)
[ "${#files[@]}" -gt 0 ] || { echo "No workflow, Kamal or OpenTofu files under $dir." >&2; exit 1; }

# The Slipway repo is named by --repo, or read from a caller line that
# already points at a repo named slipway. A renamed fork needs --repo.
if [ -z "$repo" ]; then
  mapfile -t found < <(grep -hoE 'uses:[[:space:]]*[A-Za-z0-9_.-]+/slipway/\.github/workflows/' "${files[@]}" 2>/dev/null \
    | sed -E 's/uses:[[:space:]]*//; s#/\.github/.*##' | grep -v '^<owner>/' | sort -u || true)
  if [ "${#found[@]}" -gt 1 ]; then
    echo "Several Slipway repos are referenced (${found[*]}). Pick one with --repo." >&2
    exit 2
  fi
  repo="${found[0]:-}"
fi
if ! [[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
  echo "Name the Slipway repo with --repo OWNER/REPO." >&2
  exit 2
fi
owner="${repo%%/*}"
name="${repo##*/}"
url="${url:-https://github.com/$repo}"

if [[ "$ref" =~ ^[0-9a-f]{40}$ ]]; then
  sha="$ref"
else
  refs="$(git ls-remote "$url" "refs/tags/$ref" "refs/tags/$ref^{}" "refs/heads/$ref")"
  # A peeled annotated tag names the commit, so it wins over the tag object.
  sha="$(awk -v r="refs/tags/$ref^{}" '$2==r{print $1}' <<<"$refs")"
  [ -n "$sha" ] || sha="$(awk -v r="refs/tags/$ref" '$2==r{print $1}' <<<"$refs")"
  [ -n "$sha" ] || sha="$(awk -v r="refs/heads/$ref" '$2==r{print $1}' <<<"$refs")"
  if ! [[ "$sha" =~ ^[0-9a-f]{40}$ ]]; then
    echo "Cannot resolve $ref in $url." >&2
    exit 1
  fi
fi
echo "Pinning $repo to $sha ($ref)"
comment=""
# The sed below uses # as its delimiter.
[ "$ref" = "$sha" ] || comment=" \\# ${ref//#/}"
repo_re="${repo//./\\.}"
name_re="${name//./\\.}"
image="ghcr.io/${owner,,}/${name,,}-backup"
image_re="${image//./\\.}"
pin_image="$sha"
if $check_image; then
  token="$(curl -fsS "https://ghcr.io/token?scope=repository:${owner,,}/${name,,}-backup:pull" | jq -r .token || true)"
  digest="$(curl -fsSI -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json' \
    -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
    -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' \
    "https://ghcr.io/v2/${owner,,}/${name,,}-backup/manifests/$sha" 2>/dev/null \
    | tr -d '\r' | awk 'tolower($1)=="docker-content-digest:"{print $2}' || true)"
  if [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    pin_image="$sha@$digest"
  else
    echo "No public image $image:$sha. The backup-image workflow publishes one per commit on main." >&2
    echo "GHCR makes a new package private, and the repo's visibility does not carry over." >&2
    echo "After the first publish, set the visibility of ${name,,}-backup to Public in its package settings." >&2
    echo "Otherwise pick a commit whose workflow passed, or pass --no-image-check to pin the tag alone." >&2
    exit 1
  fi
  # The digest alone proves which bytes we pin, not who built them.
  if command -v gh >/dev/null 2>&1; then
    if ! gh attestation verify "oci://$image@$digest" \
        --repo "$repo" \
        --signer-workflow "$repo/.github/workflows/backup-image.yml" \
        --source-digest "$sha" \
        --deny-self-hosted-runners >/dev/null; then
      echo "The provenance of $image@$digest does not verify against $repo at $sha." >&2
      echo "Run gh auth login if gh is not signed in. Do not pin an image that fails this check." >&2
      exit 1
    fi
    echo "Provenance verified for $image@$digest"
  else
    echo "Warning: gh is not installed, so the provenance of $image@$digest was not checked." >&2
  fi
fi

# Placeholders and earlier pins of this repo are rewritten. Other actions are left alone.
any=false
for f in "${files[@]}"; do
  tmp="$(mktemp)"
  sed -E \
    -e "s#(uses:[[:space:]]*)<owner>/${name_re}/#\\1${repo}/#" \
    -e "s#(uses:[[:space:]]*${repo_re}/\\.github/workflows/[^@[:space:]]+@)(<full-sha>|[0-9a-f]{40})([[:space:]]*\#.*)?\$#\\1${sha}${comment}#" \
    -e "s#ghcr\\.io/<owner>/${name_re}-backup:#${image}:#" \
    -e "s#(${image_re}:)(<sha>|[0-9a-f]{40})(@sha256:[0-9a-f]{64})?#\\1${pin_image}#" \
    -e "s#(git::https://github\\.com/)<owner>/${name_re}\\.git#\\1${repo}.git#" \
    -e "s#(git::https://github\\.com/${repo_re}\\.git//[^?\"]*\\?ref=)(<full-sha>|[0-9a-f]{40})#\\1${sha}#" \
    "$f" >"$tmp"
  if ! cmp -s "$f" "$tmp"; then
    any=true
    diff -u --label "$f" --label "$f" "$f" "$tmp" || true
    if $write; then
      cat "$tmp" >"$f"
    fi
  fi
  rm -f "$tmp"
done

if ! $any; then
  echo "Nothing to change."
elif $write; then
  echo "Written."
else
  echo "Dry run. Run again with --write to apply."
fi
