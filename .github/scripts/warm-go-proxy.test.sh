#!/usr/bin/env bash
# Test for warm-go-proxy.sh and for the way release.yaml calls it. A fake go binary stands first
# on the PATH and plays the proxy, so the test runs offline and never reaches proxy.golang.org.
# The fake logs every call, answers @latest with a stale version until a set number of calls,
# and can fail the query for the tag.
#
# Usage: warm-go-proxy.test.sh
# Environment: WORKFLOW overrides the release workflow under test.
set -uo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
script=$here/warm-go-proxy.sh
wf=${WORKFLOW:-$here/../workflows/release.yaml}

# An explicit template, because macOS mktemp ignores TMPDIR without one.
work=$(mktemp -d "${TMPDIR:-/tmp}/warm-go-proxy-test.XXXXXXXX")
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT

fails=0
checks=0

assert() {
  checks=$((checks + 1))
  if ! "$@"; then
    fails=$((fails + 1))
    printf 'FAIL: %s\n' "$*" >&2
  fi
}

bin=$work/bin
mkdir -p "$bin"
cat >"$bin/go" <<'FAKE'
#!/usr/bin/env bash
# Fake go. FAKE_STATE holds the call counter and the last tag asked for.
printf '%s|GOPROXY=%s|GOFLAGS=%s\n' "$*" "${GOPROXY:-}" "${GOFLAGS:-}" >>"$FAKE_STATE/log"
spec=${*: -1}
case $spec in
*@latest)
  n=$(cat "$FAKE_STATE/latest" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE_STATE/latest"
  if ((n >= ${FAKE_LATEST_AFTER:-1})); then
    cat "$FAKE_STATE/last"
  else
    echo "${FAKE_STALE:-v0.12.0}"
  fi
  ;;
*)
  tag=${spec##*@}
  echo "$tag" >"$FAKE_STATE/last"
  if [[ -n ${FAKE_TAG_ERROR:-} ]]; then
    echo "$FAKE_TAG_ERROR" >&2
    exit 1
  fi
  echo "$tag"
  ;;
esac
FAKE
chmod +x "$bin/go"

# run_case NAME VARIABLE=VALUE... runs the script against the fake and leaves the combined
# output in $out, the exit status in $rc and the call log in $log.
run_case() {
  local name=$1
  shift
  state=$work/$name
  mkdir -p "$state"
  : >"$state/log"
  out=$(env -i PATH="$bin:$PATH" HOME="$work" TMPDIR="$work" \
    FAKE_STATE="$state" DELAY=0 TRIES=5 "$@" bash "$script" 2>&1)
  rc=$?
  log=$state/log
}

calls() { grep -c -- "$1" "$log" || true; }
says() { [[ $out == *"$1"* ]]; }
eq() { [[ $1 == "$2" ]]; }

# The proxy catches up on the third round: the script succeeds and stops asking.
run_case catchup TAGS=v0.13.0 FAKE_LATEST_AFTER=3
assert eq "$rc" 0
assert eq "$(calls '@latest')" 3
assert eq "$(calls '@v0.13.0')" 3
assert says 'The Go module proxy knows github.com/ostendorf-cloud/govue@v0.13.0.'

# The first round warms the tag and only then asks for @latest.
assert eq "$(head -n1 "$log" | cut -d'|' -f1)" 'list -m -f {{.Version}} github.com/ostendorf-cloud/govue@v0.13.0'
assert eq "$(sed -n 2p "$log" | cut -d'|' -f1)" 'list -m -f {{.Version}} github.com/ostendorf-cloud/govue@latest'

# Every call asks the proxy alone: no fallback to direct, no inherited flags.
assert eq "$(grep -vc '|GOPROXY=https://proxy.golang.org|GOFLAGS=$' "$log" || true)" 0

# Already warm: one round.
run_case warm TAGS=v0.13.0 FAKE_LATEST_AFTER=1
assert eq "$rc" 0
assert eq "$(calls '@latest')" 1

# The proxy never catches up: the script fails after exactly TRIES rounds and the message names
# the stale answer, the tag and the number of rounds.
run_case stale TAGS=v0.13.0 FAKE_LATEST_AFTER=999
assert eq "$rc" 1
assert eq "$(calls '@latest')" 5
assert says '::error title=Go module proxy::After 5 rounds of 0s'
assert says '@latest with "v0.12.0", not v0.13.0'

# The proxy refuses the tag: the failure quotes its answer.
run_case refused TAGS=v0.13.0 FAKE_TAG_ERROR='reading https://proxy.golang.org/x/@v/v0.13.0.info: 404 Not Found' FAKE_LATEST_AFTER=999
assert eq "$rc" 1
assert says '404 Not Found'
assert says 'govue@v0.13.0 with "reading https://proxy.golang.org/x/@v/v0.13.0.info: 404 Not Found"'

# An odd @latest answer is quoted as it is.
run_case latesterror TAGS=v0.13.0 FAKE_LATEST_AFTER=999 FAKE_STALE='go: no matching versions'
assert eq "$rc" 1
assert says '@latest with "go: no matching versions"'

# A pre-release is warmed but @latest is never asked: it never names a pre-release.
run_case prerelease TAGS=v0.14.0-rc.1
assert eq "$rc" 0
assert eq "$(calls '@latest')" 0
assert eq "$(calls '@v0.14.0-rc.1')" 1
assert says 'is a pre-release'

# Nothing released, nothing asked.
run_case none TAGS=
assert eq "$rc" 0
assert eq "$(wc -l <"$log" | tr -d ' ')" 0
assert says 'nothing to warm'

# A tag that is not plain semver is refused before go runs, whatever it holds.
run_case badtag "TAGS=v0.13.0; touch $work/pwned"
assert eq "$rc" 1
assert eq "$(wc -l <"$log" | tr -d ' ')" 0
assert eq "$([[ -e $work/pwned ]] && echo yes || echo no)" no
assert says 'is not a plain vMAJOR.MINOR.PATCH tag'

# Several tags are warmed one after the other.
run_case several "TAGS=v0.13.0
v0.13.1" FAKE_LATEST_AFTER=1
assert eq "$rc" 0
assert eq "$(calls '@v0.13.0')" 1
assert eq "$(calls '@v0.13.1')" 1

# The workflow: the step sits after release-me, runs only when a release was made, takes the
# tags through the environment and never through the run line, and holds no secret.
q() { yq -r "$1" "$wf"; }
yeq() { [[ $(q "$1") == "$2" ]]; }
steps='.jobs.release.steps'
rel="${steps}[] | select(.uses != null and (.uses | test(\"release-me/action\")))"
warm="${steps}[] | select(.run != null and (.run | test(\"warm-go-proxy\")))"
pos() { q "$steps | to_entries | .[] | select($1) | .key"; }
assert yeq "[$rel] | length" 1
assert yeq "[$warm] | length" 1
assert yeq "$rel | .id" release
# The warm step comes after the release step and is the last step, so it cannot stop the tag
# or the release. It runs only when a release was made.
assert eq "$(pos '.value.uses // "" | test("release-me/action")')" 2
assert eq "$(pos '.value.run // "" | test("warm-go-proxy")')" "$(q "$steps | length - 1")"
assert yeq "$warm | .if" "steps.release.outputs.released == 'true'"
# The tags reach the script through the environment, never through the run line. The single
# quotes keep the expression text literal on purpose.
# shellcheck disable=SC2016
assert yeq "$warm | .env.TAGS" '${{ steps.release.outputs.tags }}'
assert yeq "$warm | .env | keys | join(\",\")" TAGS
assert yeq "$warm | .run" 'bash .github/scripts/warm-go-proxy.sh'
assert yeq "$warm | .\"timeout-minutes\"" 15
# No secret and no token in the step, and the job permissions stay as they were.
assert yeq "$warm | tojson | test(\"secrets|token\")" false
assert yeq '.permissions | length' 0
assert yeq '.jobs.release.permissions | keys | sort | join(",")' contents,pull-requests

printf '%d checks, %d failed\n' "$checks" "$fails"
[[ $fails -eq 0 ]]
