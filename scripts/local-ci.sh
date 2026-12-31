#!/usr/bin/env bash
set -euo pipefail

helper="$PWD/scripts/act_env.py"
export GIT_ALLOW_PROTOCOL=https:file
for key in commit.gpgSign tag.gpgSign push.gpgSign; do
    n=${GIT_CONFIG_COUNT:-0}
    export "GIT_CONFIG_KEY_$n=$key" "GIT_CONFIG_VALUE_$n=false" GIT_CONFIG_COUNT=$((n+1))
done
unsigned_git() {
    git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false "$@"
}
sha=$(unsigned_git rev-parse HEAD)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/toolsy.XXXXXXXX")
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
unsigned_git clone -q --no-local . "$tmp/source"
cd "$tmp/source"
unsigned_git checkout -q --detach "$sha"
unsigned_git remote set-url origin https://github.com/skosovsky/toolsy.git
mkdir "$tmp/home" "$tmp/integration"
if [[ ${1:-} == --warm ]]; then
    python3 "$helper" run "$tmp/home" "$tmp/integration" push -W scripts/warm.yml 2>&1 | tee "$tmp/warm.log"
    grep -Fq "Job succeeded" "$tmp/warm.log" || { echo "Warm job did not complete" >&2; exit 1; }
    exit 0
fi
result=0
for fixture in pr main tag; do
    event=push
    case "$fixture" in
        pr)
            event=pull_request
            payload='{"number":69,"action":"synchronize","pull_request":{"head":{"ref":"local","sha":"'$sha'"},"base":{"ref":"main"}}}'
            ;;
        main) payload='{"ref":"refs/heads/main","after":"'$sha'"}' ;;
        tag) payload='{"ref":"refs/tags/v0.0.0-local","after":"'$sha'"}' ;;
    esac
    printf '%s\n' "$payload" > "$tmp/event.json"
    code=0
    python3 "$helper" run "$tmp/home" "$tmp/integration" \
        "$event" -W .github/workflows/ci.yml -e "$tmp/event.json" 2>&1 | tee "$tmp/job.log" || code=$?
    if ((code == 0)) && ! grep -Fq 'Job succeeded' "$tmp/job.log"; then
        echo "No completed check job for $fixture" >&2
        code=1
    fi
    printf '%s %s exit=%d\n' "$sha" "$fixture" "$code"
    if ((code)); then result=$code; fi
done
exit "$result"
