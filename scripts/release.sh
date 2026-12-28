#!/usr/bin/env bash
# Isolated, exact-source releases. No caller files or refs are changed.
set -euo pipefail
export GOWORK=off GIT_ALLOW_PROTOCOL=https:file GIT_NO_REPLACE_OBJECTS=1
umask 077
for key in commit.gpgSign tag.gpgSign push.gpgSign; do
  n=${GIT_CONFIG_COUNT:-0}
  export "GIT_CONFIG_KEY_$n=$key" "GIT_CONFIG_VALUE_$n=false" GIT_CONFIG_COUNT=$((n+1))
done
git() { command git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false "$@"; }
unset MAKEFLAGS MAKEOVERRIDES MODULES MFLAGS MAKEFILES RELEASE_MODULES
fail() { echo "release: $*" >&2; exit 1; }
for key in GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_CONFIG; do
  [[ -z ${!key:-} ]] || fail "unsupported repository selector: $key"
done
repo=$(git rev-parse --show-toplevel)
cd "$repo"
common=$(git rev-parse --git-common-dir)
[[ "$common" = /* ]] || common="$repo/$common"
base="$common/library-releases"
[[ ! -L "$base" ]] || fail 'state directory must not be a symlink'
mkdir -p "$base"
for legacy in "$common"/*-releases; do
  [[ "$legacy" == "$base" ]] && continue
  [[ ! -e "$legacy/active" && ! -e "$legacy/shell-active" ]] || fail "legacy active release at $legacy; inspect/finish with the previous tooling revision"
done
active="$base/active"
lock="$base/lock"
mkdir "$lock" 2>/dev/null || fail "another release is running; inspect stale lock manually: $lock"
preflight=
cleanup() {
  if [[ -n "$preflight" && "$preflight" == "$base"/preflight.* && -d "$preflight" && ! -L "$preflight" ]]; then
    rm -rf -- "$preflight" || echo 'release: could not remove temporary preflight' >&2
  fi
  rm -f -- "$lock/go.mod"
  rmdir "$lock" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
put() {
  [[ ! -L "$active/$1" && ! -L "$active/$1.tmp" ]] || fail "record must not be a symlink: $1"
  printf '%s\n' "$2" > "$active/$1.tmp"; mv "$active/$1.tmp" "$active/$1"
}
get() { [[ -f "$active/$1" && ! -L "$active/$1" ]] || fail "invalid record $1"; cat "$active/$1"; }
clean() {
  local changes
  changes=$(git status --porcelain --untracked-files=no) || fail 'cannot inspect caller state'
  [[ -z "$changes" ]] || fail 'tracked files and index must be clean'
}
clean_checkout() {
  local changes
  changes=$(git -C "$checkout" status --porcelain --ignored --untracked-files=all) || fail 'cannot inspect candidate state'
  [[ -z "$changes" ]] || fail 'candidate is dirty'
}
main_source() {
  [[ $(git symbolic-ref --quiet HEAD) == refs/heads/main ]] || fail 'release requires local main checkout'
  git merge-base --is-ancestor "$source" refs/heads/main || fail 'source must belong to local main'
}
destination() {
  local url push
  url=$(git config --get-all remote.origin.url) || return 1
  push=$(git config --get-all remote.origin.pushurl) || [[ $? == 1 ]] || return 1
  [[ -n "$url" && "$url" != *$'\n'* && ( -z "$push" || "$push" == "$url" ) ]] || return 1
  local effective effective_push
  effective=$(git remote get-url --all origin) || return 1
  effective_push=$(git remote get-url --all --push origin) || return 1
  [[ "$effective" == "$url" && "$effective_push" == "$url" ]] || return 1
  case "$url" in
    git@github.com:skosovsky/toolsy.git|ssh://git@github.com/skosovsky/toolsy.git|https://github.com/skosovsky/toolsy.git)
      url=https://github.com/skosovsky/toolsy.git;;
    /*) ;;
    *) return 1;;
  esac
  printf '%s\n' "$url"
}
check_url() {
  local dir=$1 url=$2
  local resolved
  resolved=$(git -C "$dir" ls-remote --get-url -- "$url") || fail 'cannot resolve URL'
  [[ "$resolved" == "$url" ]] || fail 'URL rewrite blocked'
  # Explicitly read push rules as NUL-delimited records (keys may contain spaces).
  python3 - "$dir" "$url" <<'CHECK' || fail 'cannot verify push URL rewrite'
import os, subprocess, sys
cmd = ["git", "-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false", "-c", "push.gpgSign=false",
       "-C", sys.argv[1], "config", "-z"]
# An explicit URL is still interpreted as a remote name if configured.
names = subprocess.run([*cmd, "--name-only", "--get-regexp", r"^remote\."], stdout=subprocess.PIPE)
if names.returncode not in (0, 1):
    sys.exit("cannot list remote names")
for key in names.stdout.split(b"\0"):
    if key.removeprefix(b"remote.").rpartition(b".")[0] == os.fsencode(sys.argv[2]):
        sys.exit("URL shadows a remote name")
rules = subprocess.run([*cmd, "--get-regexp", r"^url\..*\.pushinsteadof$"], stdout=subprocess.PIPE)
if rules.returncode not in (0, 1):
    sys.exit("cannot read URL rules")
for record in rules.stdout.split(b"\0"):
    if record and os.fsencode(sys.argv[2]).startswith(record.partition(b"\n")[2]):
        sys.exit("push URL rewrite blocked")
CHECK
}
remote=$(destination) || fail 'invalid origin or URL rewrite'
check_url "$repo" "$remote"
check_destination() {
  [[ $(destination) == "$remote" ]] || fail 'destination changed'
  check_url "$repo" "$remote"
  check_url "$checkout" "$remote"
}
notice() {
  [[ "$kind" == break ]] || return 0
  local file="docs/releases/$version/NOTICE.md"
  [[ $(git ls-tree "$source" -- "$file") == 100???\ blob* && $(git cat-file -s "$source:$file") -gt 0 ]] || fail "missing tracked $file"
}
remote_main() {
  local rows
  check_destination
  rows=$(git ls-remote --refs -- "$remote" refs/heads/main) || return 1
  remote_oid=$(printf '%s\n' "$rows" | awk '$2=="refs/heads/main" {print $1}') || return 1
  [[ "$remote_oid" =~ ^[0-9a-f]{40}$ ]] || return 1
  git -C "$checkout" fetch --quiet --no-tags -- "$remote" "$remote_oid" || return 1
}
fast_forward() {
  remote_main || fail 'cannot read existing remote main'
  git -C "$checkout" merge-base --is-ancestor "$remote_oid" "$source" || fail 'remote main cannot fast-forward to selected source'
  put remote-main "$remote_oid"
}
source_inventory() {
  local inventory root_path
  inventory=$(git ls-tree -r --name-only "$source" |
    awk '/(^|\/)go[.]mod$/ && !/(^|\/)([.]|vendor\/)/ {if ($0=="go.mod") print "."; else {sub("/go[.]mod$", ""); print}}' |
    LC_ALL=C sort)
  get modules >/dev/null
  [[ -n "$inventory" ]] && printf '%s\n' "$inventory" | cmp -s - "$active/modules" || fail 'source module inventory changed'
  get module-paths >/dev/null
  git show "$source:go.mod" > "$lock/go.mod" || fail 'cannot read source module'
  root_path=$(go mod edit -json "$lock/go.mod" | python3 -c 'import json,sys; print(json.load(sys.stdin)["Module"]["Path"])') || fail 'invalid source module'
  awk -v root="$root_path" '{print ($0 == "." ? root : root "/" $0)}' "$active/modules" |
    cmp -s - "$active/module-paths" || fail 'source module paths changed'
}
expected_refs() {
  local module ref candidate
  candidate=$(get candidate)
  [[ "$candidate" =~ ^[0-9a-f]{40}$ ]] || fail 'invalid candidate record'
  while IFS= read -r module; do
    ref="refs/tags/$version"; [[ "$module" == . ]] || ref="refs/tags/$module/$version"
    printf '%s %s\n' "$ref" "$candidate"
  done < "$active/modules"
}
check_refs() {
  local expected
  source_inventory
  expected=$(expected_refs)
  get refs >/dev/null
  [[ -n "$expected" ]] && printf '%s\n' "$expected" | cmp -s - "$active/refs" || fail 'ref inventory record changed'
}
observe() {
  local rows ref oid found count=0 total=0 delivered=0
  check_refs
  if ! remote_main; then put status unknown; return 1; fi
  if git -C "$checkout" merge-base --is-ancestor "$source" "$remote_oid"; then delivered=1; fi
  if ! rows=$(git ls-remote --refs -- "$remote" 'refs/tags/*'); then put status unknown; return 1; fi
  while IFS=' ' read -r ref oid; do
    [[ -n "$ref" ]] || continue
    total=$((total+1))
    found=$(printf '%s\n' "$rows" | awk -v r="$ref" '$2==r {print $1}') || { put status unknown; return 1; }
    if [[ -n "$found" && "$found" != "$oid" ]]; then put status collision; return 1; fi
    [[ -z "$found" ]] || count=$((count+1))
  done < "$active/refs"
  (( total > 0 )) || fail 'empty ref inventory'
  if (( count == total && delivered == 1 )); then put status complete
  elif (( count == 0 )); then put status none
  else put status partial; fi
}
load() {
  [[ -d "$active" && ! -L "$active" ]] || fail 'no active shell release'
  [[ $(get format) == 4 ]] || fail 'unsupported active record format; recover using its original tooling revision'
  [[ $(get branch) == refs/heads/main ]] || fail 'release branch record changed'
  [[ $(get remote) == "$remote" ]] || fail 'origin destination changed'
  source=$(get source); version=$(get version); kind=$(get kind)
  [[ "$source" =~ ^[0-9a-f]{40}$ && "$version" =~ ^v[01]\.[0-9]+\.[0-9]+$ ]] || fail 'invalid source/version record'
  [[ "$kind" == patch || "$kind" == break ]] || fail 'invalid release kind'
  case "$(get status)" in none|unknown|collision|partial|complete) ;; *) fail 'invalid publication status';; esac
  case "$(get phase)" in preparing|prepared) ;; *) fail 'invalid preparation phase';; esac
  checkout="$active/checkout"
  source_inventory
  notice
  [[ -d "$checkout/.git" && ! -L "$checkout" && ! -L "$checkout/.git" ]] || fail 'invalid candidate checkout'
}
validate() {
  local candidate parent changed path expected module ref allowed
  for path in modules refs files module-paths; do get "$path" >/dev/null; done
  candidate=$(get candidate)
  [[ "$candidate" =~ ^[0-9a-f]{40}$ && $(git -C "$checkout" rev-parse HEAD) == "$candidate" ]] || fail 'candidate identity changed'
  clean_checkout
  expected=$(cd "$checkout" && make --no-print-directory -s modules)
  [[ "$expected" == "$(get modules)" ]] || fail 'module inventory record changed'
  if [[ "$candidate" != "$source" ]]; then
    parent=$(git -C "$checkout" rev-list --parents -n 1 HEAD)
    [[ "$parent" == "$candidate $source" ]] || fail 'candidate ancestry changed'
  fi
  check_refs
  allowed=$(while IFS= read -r module; do
    if [[ "$module" == . ]]; then printf 'go.mod\ngo.sum\n'; else printf '%s/go.mod\n%s/go.sum\n' "$module" "$module"; fi
  done < "$active/modules")
  [[ "$(cat "$active/files")" == "$allowed" ]] || fail 'manifest allowlist record changed'
  changed=$(git -C "$checkout" diff --name-only "$source" "$candidate")
  while IFS= read -r path; do
    [[ -z "$path" ]] || grep -Fxq -- "$path" "$active/files" || fail "unexpected candidate file: $path"
  done <<< "$changed"
  while IFS=' ' read -r ref oid; do
    [[ "$oid" == "$candidate" ]] || fail 'ref record changed'
    [[ $(git -C "$checkout" rev-parse "$ref") == "$candidate" ]] || fail 'candidate tag changed'
  done < "$active/refs"
}
local_tag() {
  local dir=$1 ref=$2 code
  if git -C "$dir" show-ref --exists "$ref" 2>/dev/null; then
    git -C "$dir" show-ref --verify --hash "$ref" || fail 'cannot resolve existing tag'
  else
    code=$?
    [[ $code == 2 ]] || fail 'cannot establish local tag absence'
  fi
}
require_available() {
  local ref=$1 existing found
  existing=$(local_tag "$repo" "$ref")
  [[ -z "$existing" ]] || fail "local tag collision: $ref"
  found=$(printf '%s\n' "$rows" | awk -v r="$ref" '$2==r') || fail 'cannot verify remote refs'
  [[ -z "$found" ]] || fail "remote tag collision: $ref"
}
seal() {
  local module ref oid existing
  local planned
  planned=$(expected_refs)
  while IFS= read -r module; do
    ref="refs/tags/$version"; [[ "$module" == . ]] || ref="refs/tags/$module/$version"
    oid=$(get candidate)
    existing=$(local_tag "$checkout" "$ref")
    [[ -z "$existing" || "$existing" == "$oid" ]] || fail "isolated tag collision: $ref"
    [[ -n "$existing" ]] || git -C "$checkout" update-ref "$ref" "$oid" "$(printf '%040d' 0)"
  done < "$active/modules"
  put refs "$planned"
}
prepare() {
  local module modpath file
  [[ $(git -C "$checkout" rev-parse HEAD) == "$source" ]] || fail 'preparation interrupted; inspect and abandon'
  clean_checkout
  : > "$active/files"
  while IFS= read -r module; do
    [[ "$module" == . || "$module" =~ ^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$ ]] || fail "invalid module: $module"
    [[ "$module" != *..* ]] || fail 'invalid module traversal'
    modpath="$checkout/$module/go.mod"
    [[ -f "$modpath" && ! -L "$modpath" ]] || fail "invalid manifest: $module"
    [[ ! -L "$checkout/$module/go.sum" ]] || fail "invalid checksum file: $module"
    file=go.mod; [[ "$module" == . ]] || file="$module/go.mod"
    printf '%s\n' "$file" >> "$active/files"
    if [[ "$module" == . ]]; then printf 'go.sum\n' >> "$active/files"; else printf '%s/go.sum\n' "$module" >> "$active/files"; fi
  done < "$active/modules"
  (cd "$checkout" && python3 "$repo/scripts/graph.py" "$active" "$version" prepare)
  while IFS= read -r file; do
    [[ ! -L "$checkout/$file" ]] || fail "manifest must not be a symlink: $file"
    if [[ -f "$checkout/$file" ]]; then git -C "$checkout" add -- "$file"; fi
  done < "$active/files"
  if ! git -C "$checkout" diff --cached --quiet; then git -C "$checkout" commit --no-gpg-sign --quiet -m "chore: release $version"; fi
  put candidate "$(git -C "$checkout" rev-parse HEAD)"
  seal
  put phase prepared
}
next_version() {
  local latest major minor patch
    rows=$(git ls-remote --refs -- "$remote" 'refs/tags/*')
    latest=$(printf '%s\n' "$rows" | awk '$2 ~ /^refs\/tags\/v(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$/ { print substr($2,12) }' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)
    IFS=. read -r major minor patch <<< "${latest:-0.0.0}"
    if [[ "$kind" == patch ]]; then patch=$((patch+1)); elif (( major == 0 )); then minor=$((minor+1)); patch=0; else fail 'v2+ requires a semantic import-version migration'; fi
    next="v$major.$minor.$patch"
}
fresh() {
  check_destination
  next_version
  [[ "$next" == "$version" ]] || fail 'remote version changed'
  while read -r ref oid; do
    require_available "$ref"
  done < "$active/refs"
}
receipt() {
  printf '%s\n' "$source" "$(get candidate)" "$version" "$kind" "$remote"
  get modules
  get module-paths
  if [[ ${TOOLSY_DEV_NO_CGROUPS:-0} == 1 ]]; then
    printf '%s\n' 'docker-profile: allow-no-cgroups'
  fi
}
gate() {
  local expected
  if [[ ${TOOLSY_DEV_NO_CGROUPS:-0} == 1 ]]; then
    echo 'Docker verification permits trusted fixtures without cgroup limits when the driver is none.'
  fi
  expected=$(receipt)
  if [[ ! -e "$active/verified" ]]; then
    (cd "$checkout" && python3 "$repo/scripts/graph.py" "$active" "$version" verify)
    validate
    [[ "$expected" == "$(receipt)" ]] || fail 'candidate changed during checks'
    put verified "$expected"
  fi
  [[ "$(get verified)" == "$expected" ]] || fail 'gate receipt mismatch'
}
operation=${1:-}
case "$operation" in
 inspect)
  load
  if [[ -e "$active/refs" || $(get phase) == prepared ]]; then
    validate
    observe || true
  fi
  for field in format branch remote-main source version kind phase candidate status; do [[ ! -f "$active/$field" ]] || printf '%s: %s\n' "$field" "$(get "$field")"; done
  exit 0;;
 abandon)
  load; clean
  if [[ -e "$active/refs" || -L "$active/refs" || $(get phase) == prepared ]]; then
    check_refs
  fi
  if [[ -e "$active/verified" || -L "$active/verified" ]]; then
    [[ $(get verified) == "$(receipt)" ]] || fail 'verification record changed'
  fi
  [[ ! -e "$active/attempted" && ! -L "$active/attempted" && $(get status) == none ]] || fail 'publication may have started'
  remote_main || fail 'unknown remote'
  [[ "$remote_oid" == "$(get remote-main)" ]] || fail 'remote main changed'
  rows=$(git ls-remote --refs -- "$remote" 'refs/tags/*')
  while IFS= read -r module; do
    ref="refs/tags/$version"; [[ "$module" == . ]] || ref="refs/tags/$module/$version"
    found=$(printf '%s\n' "$rows" | awk -v r="$ref" '$2==r') || fail 'cannot verify remote refs'
    [[ -z "$found" ]] || fail 'tag exists'
  done < "$active/modules"
  mkdir -p "$base/history"
  archive=$(mktemp -d "$base/history/abandoned.XXXXXXXX")
  mv "$active" "$archive/record"; exit 0;;
 finish)
  load; clean; validate
  [[ $(get verified) == "$(receipt)" ]] || fail 'unverified candidate'
  observe || fail 'cannot confirm publication'
  [[ $(get status) == complete ]] || fail 'publication is not complete'
  mkdir -p "$base/history"; mv "$active" "$base/history/$version-$(get candidate)-shell"; exit 0;;
 resume)
  load; clean; main_source
  [[ $(get status) != unknown && $(get status) != collision ]] || fail 'run inspect before resuming an unknown/colliding publication';;
 patch|break)
  clean
  [[ -z ${2:-} || "$2" =~ ^[0-9a-f]{40}$ ]] || fail 'RELEASE_SOURCE must be a full commit SHA'
  requested=$(git rev-parse --verify "${2:-HEAD}^{commit}")
  source="$requested"; main_source
  if [[ -e "$active" ]]; then
    load
    [[ "$source" == "$requested" && "$kind" == "$operation" ]] || fail 'finish or resume the existing candidate first'
    [[ $(get status) != unknown && $(get status) != collision ]] || fail 'run inspect before retry'
  else
    kind="$operation"; next_version; version="$next"
    notice
    preflight=$(mktemp -d "$base/preflight.XXXXXXXX")
    active="$preflight"
    put format 4; put branch refs/heads/main
    put source "$source"; put version "$version"; put kind "$kind"; put remote "$remote"; put phase preparing; put status none
    checkout="$active/checkout"
    git init --quiet "$checkout"
    check_url "$checkout" "$repo"
    git -C "$checkout" fetch --quiet --no-tags "$repo" "$source"
    git -C "$checkout" config core.hooksPath /dev/null
    git -C "$checkout" checkout --quiet --detach "$source"
    for key in user.name user.email; do
      value=$(git config --get "$key" || true); [[ -z "$value" ]] || git -C "$checkout" config "$key" "$value"
    done
    (cd "$checkout" && unset MAKEFLAGS MAKEOVERRIDES MODULES && make --no-print-directory -s modules) > "$active/modules"
    [[ $(head -n 1 "$active/modules") == . && $(sort "$active/modules" | uniq -d | wc -l | tr -d ' ') == 0 ]] || fail 'invalid release module inventory'
    : > "$active/module-paths"
    while IFS= read -r module; do
      [[ "$module" == . || "$module" =~ ^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$ ]] || fail 'invalid module directory'
      [[ "$module" != *..* ]] || fail 'invalid module traversal'
      file=go.mod; [[ "$module" == . ]] || file="$module/go.mod"
      mode=$(git -C "$checkout" ls-tree "$source" -- "$file" | awk '{print $1}')
      [[ "$mode" == 100644 || "$mode" == 100755 ]] || fail "manifest must be a tracked regular file: $file"
      [[ ! -L "$checkout/$module/go.sum" ]] || fail "invalid checksum file: $module"
      path=$(cd "$checkout/$module" && go list -m -f '{{.Path}}')
      [[ "$module" == . || "$path" == "$(head -n 1 "$active/module-paths")/$module" ]] || fail "unexpected module path: $path"
      printf '%s\n' "$path" >> "$active/module-paths"
      ref="refs/tags/$version"; [[ "$module" == . ]] || ref="refs/tags/$module/$version"
      require_available "$ref"
    done < "$active/modules"
    source_inventory
    (cd "$checkout" && python3 "$repo/scripts/graph.py" "$active" "$version" preflight)
    fast_forward
    mv "$active" "$base/active"
    preflight=
    active="$base/active"; checkout="$active/checkout"
  fi;;
 *) fail 'usage: release.sh patch|break [SOURCE] | inspect|resume|finish|abandon';;
esac
if [[ $(get phase) != prepared ]]; then
  if [[ -f "$active/candidate" ]]; then
    [[ $(git -C "$checkout" rev-parse HEAD) == "$(get candidate)" ]] || fail 'interrupted candidate identity changed'
    clean_checkout
    seal; validate; put phase prepared
  else prepare; fi
fi
validate
observe || fail "publication $(get status); inspect before retry"
if [[ $(get status) == complete ]]; then
  [[ $(get verified) == "$(receipt)" ]] || fail 'unverified candidate'
else
  [[ $(get status) == none ]] || fail 'partial publication'
  fast_forward
  fresh
  gate
  fresh
  confirmed=$(receipt)
  planned_refs=$(expected_refs)
  printf 'Source: %s\nCandidate: %s\nVersion: %s\nDestination: %s\n' "$source" "$(get candidate)" "$version" "$remote"
  printf 'refs/heads/main %s\n' "$source"
  printf '%s\n' "$planned_refs"
  [[ "$remote" != https:* || -t 0 ]] || fail 'interactive terminal required'
  read -r -p 'Publish these exact refs? [y/N] ' answer
  [[ "$answer" == y || "$answer" == Y ]] || fail 'aborted; candidate retained'
  clean; main_source; validate; fresh; fast_forward
  [[ $(get verified) == "$confirmed" && $(receipt) == "$confirmed" && $(expected_refs) == "$planned_refs" ]] || fail 'gate changed'
  refs=("$source:refs/heads/main")
  while IFS=' ' read -r ref oid; do refs+=("$oid:$ref"); done <<< "$planned_refs"
  put attempted yes
  put status unknown
  git -C "$checkout" push --atomic --no-signed --no-follow-tags -- "$remote" "${refs[@]}" || true
  observe || fail 'publication unknown/collision; run inspect'
  [[ $(get status) == complete ]] || fail "publication $(get status); candidate retained"
fi
printf 'Published and verified remote refs for %s (%s). Run release.sh finish to archive the record.\n' "$version" "$(get candidate)"
