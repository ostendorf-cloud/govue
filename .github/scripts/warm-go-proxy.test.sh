#!/usr/bin/env bash
# Test for warm-go-proxy.sh and for the way release.yaml calls it. A fake go binary stands first
# on the PATH and plays the proxy, so the test runs offline and never reaches proxy.golang.org.
# The fake logs every call and keeps the tags the proxy has learned: the ones asked for so far
# and the ones in FAKE_PROXY_TAGS. It answers @latest with a stale version until a set number of
# calls and then with the highest stable tag it knows, as the real proxy does. It can also fail
# the query for the tag.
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
# Fake go. FAKE_STATE holds the call counter and the tags the proxy knows.
printf '%s|GOPROXY=%s|GOFLAGS=%s|GOPRIVATE=%s|GONOPROXY=%s\n' "$*" "${GOPROXY:-}" "${GOFLAGS:-}" \
  "${GOPRIVATE:-}" "${GONOPROXY:-}" >>"$FAKE_STATE/log"
spec=${*: -1}
case $spec in
*@latest)
  n=$(cat "$FAKE_STATE/latest" 2>/dev/null || echo 0)
  n=$((n + 1))
  echo "$n" >"$FAKE_STATE/latest"
  if ((n >= ${FAKE_LATEST_AFTER:-1})); then
    { tr ' ' '\n' <<<"${FAKE_PROXY_TAGS:-}"; cat "$FAKE_STATE/known"; } | grep -v -e '-' -e '^$' | sort -V | tail -n1
  else
    echo "${FAKE_STALE:-v0.12.0}"
  fi
  ;;
*)
  tag=${spec##*@}
  echo "$tag" >>"$FAKE_STATE/known"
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
  : >"$state/known"
  # The runner environment holds values that would send go around the proxy. The script must
  # clear them.
  out=$(env -i PATH="$bin:$PATH" HOME="$work" TMPDIR="$work" \
    GOFLAGS=-mod=mod GOPRIVATE='*' GONOPROXY='*' \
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

# Every call asks the proxy alone: no fallback to direct, no inherited flags, and no GOPRIVATE
# or GONOPROXY from the runner, which would skip the proxy for the module.
assert eq "$(grep -vc '|GOPROXY=https://proxy.golang.org|GOFLAGS=|GOPRIVATE=|GONOPROXY=$' "$log" || true)" 0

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

# Several tags are warmed one after the other. The proxy already names the higher tag as latest,
# so waiting for @latest on the lower tag would never end: only the highest stable tag waits.
run_case several "TAGS=v0.13.0
v0.13.1" FAKE_LATEST_AFTER=1 FAKE_PROXY_TAGS='v0.13.0 v0.13.1'
assert eq "$rc" 0
assert eq "$(calls '@v0.13.0')" 1
assert eq "$(calls '@v0.13.1')" 1
assert eq "$(calls '@latest')" 1
assert says 'v0.13.0 is not the highest stable tag of this run, @latest names v0.13.1'

# The order of the tags does not matter, and a pre-release never counts as the highest.
run_case severalrev "TAGS=v0.9.0
v0.13.1
v0.14.0-rc.1" FAKE_LATEST_AFTER=1 FAKE_PROXY_TAGS='v0.9.0 v0.13.1'
assert eq "$rc" 0
assert eq "$(calls '@latest')" 1
assert eq "$(calls '@v0.13.1')" 1
assert says 'v0.9.0 is not the highest stable tag of this run, @latest names v0.13.1'
assert says 'v0.14.0-rc.1 is a pre-release'

# The highest tag still waits for a stale @latest and fails when the proxy never catches up.
run_case severalstale "TAGS=v0.13.0
v0.13.1" FAKE_LATEST_AFTER=999
assert eq "$rc" 1
assert eq "$(calls '@latest')" 5
assert says 'govue@v0.13.1 with'

# The workflow: the warm step is a job of its own, so the release job holds the only token and
# runs nothing after release-me. The warm job needs the release job, runs only when a release
# was made, has no permission and no secret, takes the tags through the environment and never
# through the run line, and keeps no credential in .git/config.
q() { yq -r "$1" "$wf"; }
yeq() { [[ $(q "$1") == "$2" ]]; }
rsteps='.jobs.release.steps'
wj='.jobs."warm-go-proxy"'
wsteps="$wj.steps"
rel="${rsteps}[] | select(.uses != null and (.uses | test(\"release-me/action\")))"
warm="${wsteps}[] | select(.run != null and (.run | test(\"warm-go-proxy\")))"
mise="${wsteps}[] | select(.uses != null and (.uses | test(\"jdx/mise-action@\")))"
checkout="${wsteps}[] | select(.uses != null and (.uses | test(\"actions/checkout@\")))"
assert yeq "[$rel] | length" 1
assert yeq "$rel | .id" release
# The release job ends with release-me, and nothing in it runs the script.
assert yeq "$rsteps | .[-1] | .id" release
assert yeq "$rsteps | tojson | test(\"warm-go-proxy|mise-action\")" false
assert yeq "$rsteps | length" 3
# The release job hands the result to the warm job as outputs.
# shellcheck disable=SC2016
assert yeq '.jobs.release.outputs.released' '${{ steps.release.outputs.released }}'
# shellcheck disable=SC2016
assert yeq '.jobs.release.outputs.tags' '${{ steps.release.outputs.tags }}'
# The warm job runs after the release job, only when a release was made, so it cannot stop the
# tag or the release, and it can be re-run alone.
assert yeq "$wj.needs" release
assert yeq "$wj.if" "needs.release.outputs.released == 'true'"
assert yeq "$wj.\"timeout-minutes\"" 15
# No permission at the job, no secret and no token anywhere in the job.
assert yeq "$wj.permissions | length" 0
assert yeq "$wj | tojson | test(\"secrets|token\")" false
# The checkout keeps no credential, and mise-action restores no cache.
assert yeq "[$checkout] | length" 1
assert yeq "$checkout | .with.\"persist-credentials\"" false
assert yeq "[$mise] | length" 1
assert yeq "$mise | .with.cache" false
assert yeq "$mise | .with.install_args" go
# The tags reach the script through the environment, never through the run line. The single
# quotes keep the expression text literal on purpose.
assert yeq "[$warm] | length" 1
# shellcheck disable=SC2016
assert yeq "$warm | .env.TAGS" '${{ needs.release.outputs.tags }}'
assert yeq "$warm | .env | keys | join(\",\")" TAGS
assert yeq "$warm | .run" 'bash .github/scripts/warm-go-proxy.sh'
# Order in the warm job: checkout, mise, script.
assert yeq "$wsteps | length" 3
assert yeq "$wsteps | .[0].uses | test(\"actions/checkout@\")" true
assert yeq "$wsteps | .[1].uses | test(\"jdx/mise-action@\")" true
assert yeq "$wsteps | .[2].run | test(\"warm-go-proxy\")" true
# The action pins are the ones of checks.yaml.
checks_wf=$here/../workflows/checks.yaml
for action in actions/checkout jdx/mise-action; do
  want=$(yq -r "[.jobs[].steps[]?.uses | select(. != null and test(\"^$action@\"))] | unique | .[0]" "$checks_wf")
  assert yeq "[$wj.steps[].uses | select(. != null and test(\"^$action@\"))] | .[0]" "$want"
done
# The workflow and the release job keep their permissions.
assert yeq '.permissions | length' 0
assert yeq '.jobs.release.permissions | keys | sort | join(",")' contents,pull-requests

printf '%d checks, %d failed\n' "$checks" "$fails"
[[ $fails -eq 0 ]]
