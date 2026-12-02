#!/usr/bin/env bash
# Warms the Go module proxy after a release tag exists. proxy.golang.org can answer @latest
# with the previous version for a while after a tag, and it learns the new one when the first
# request names it. A consumer whose Renovate run happens in that window gets no go.mod and
# go.sum change, so the two halves of a release drift. This script asks for @<tag> and then
# for @latest, and waits until @latest names the tag.
#
# Usage: warm-go-proxy.sh
# Environment:
#   TAGS    the tags to warm, one per line, as the tags output of the release-me action. Empty
#           means nothing was released and the script does nothing.
#   MODULE  the module path, default github.com/ostendorf-cloud/govue.
#   TRIES   how many rounds to wait for each tag, default 30.
#   DELAY   seconds between two rounds, default 20.
#
# A pre-release tag is only warmed: @latest never names one, so it is not waited for. The same
# holds for a stable tag that is not the highest of the run.
set -euo pipefail

module=${MODULE:-github.com/ostendorf-cloud/govue}
tries=${TRIES:-30}
delay=${DELAY:-20}
tags=${TAGS:-}

work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/warm-go-proxy.XXXXXXXX")
# The module cache can hold read only directories, so the cleanup makes them writable first.
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

# Ask the proxy itself, never the origin: a fallback to direct would resolve @latest from git and
# hide the stale answer this script exists to catch. An empty module cache means every query is
# a request, and a directory without go.mod keeps go from answering for the main module.
export GOPROXY=https://proxy.golang.org
export GOFLAGS=
export GOPRIVATE=
export GONOPROXY=
export GOWORK=off
export GOMODCACHE="$work/modcache"
cd "$work"

# query asks the proxy for one version and sets answer to what it said on one line, and failed
# to 1 when the go command failed.
answer=
failed=0
query() {
  local out
  failed=0
  out=$(go list -m -f '{{.Version}}' "$module@$1" 2>&1) || failed=1
  answer=${out//$'\n'/ }
  answer=${answer%"${answer##*[![:space:]]}"}
}

# warm returns 0 once the proxy answers as wanted. It leaves the last answers in tag_answer and
# latest_answer for the failure message.
tag_answer=
latest_answer=
warm() {
  local tag=$1 wait_latest=$2 i
  for ((i = 1; i <= tries; i++)); do
    query "$tag"
    tag_answer=$answer
    tag_failed=$failed
    latest_answer='(not asked)'
    if [[ $wait_latest == true ]]; then
      query latest
      latest_answer=$answer
      printf 'round %d of %d: %s@%s says "%s", @latest says "%s"\n' \
        "$i" "$tries" "$module" "$tag" "$tag_answer" "$latest_answer"
      if [[ $failed -eq 0 && $latest_answer == "$tag" ]]; then
        return 0
      fi
    else
      printf 'round %d of %d: %s@%s says "%s"\n' "$i" "$tries" "$module" "$tag" "$tag_answer"
      if [[ $tag_failed -eq 0 && $tag_answer == "$tag" ]]; then
        return 0
      fi
    fi
    if ((i < tries)); then
      sleep "$delay"
    fi
  done
  return 1
}

if [[ -z ${tags//[[:space:]]/} ]]; then
  echo "No tag was released, nothing to warm."
  exit 0
fi

tag_pattern='^v([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$'

# newer returns 0 when the stable tag $1 is a higher version than the stable tag $2.
newer() {
  local a b i
  [[ $1 =~ $tag_pattern ]] && a=("${BASH_REMATCH[@]:1:3}")
  [[ $2 =~ $tag_pattern ]] && b=("${BASH_REMATCH[@]:1:3}")
  for i in 0 1 2; do
    if ((10#${a[i]} != 10#${b[i]})); then
      ((10#${a[i]} > 10#${b[i]}))
      return
    fi
  done
  return 1
}

# @latest names the highest stable tag only. With several tags in one run, waiting for it on a
# lower one would fail once the proxy knows the higher one, so only the highest is waited for.
highest=
while IFS= read -r tag; do
  [[ $tag =~ $tag_pattern && $tag != *-* ]] || continue
  if [[ -z $highest ]] || newer "$tag" "$highest"; then
    highest=$tag
  fi
done <<<"$tags"

status=0
while IFS= read -r tag; do
  [[ -n $tag ]] || continue
  if [[ ! $tag =~ $tag_pattern ]]; then
    printf '::error title=Go module proxy::The tag %q is not a plain vMAJOR.MINOR.PATCH tag, the proxy was not asked.\n' "$tag"
    status=1
    continue
  fi
  wait_latest=false
  if [[ $tag == *-* ]]; then
    echo "$tag is a pre-release, @latest never names it, so only $module@$tag is warmed."
  elif [[ $tag == "$highest" ]]; then
    wait_latest=true
  else
    echo "$tag is not the highest stable tag of this run, @latest names $highest, so only $module@$tag is warmed."
  fi
  if warm "$tag" "$wait_latest"; then
    echo "The Go module proxy knows $module@$tag."
  else
    printf '::error title=Go module proxy::After %d rounds of %ds the proxy answers %s@%s with "%s" and @latest with "%s", not %s.\n' \
      "$tries" "$delay" "$module" "$tag" "$tag_answer" "$latest_answer" "$tag"
    status=1
  fi
done <<<"$tags"

exit "$status"
