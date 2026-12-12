#!/usr/bin/env bash
# Benchmark reel against kubectl / helm on YOUR cluster.
#
#   CONTEXT=my-ctx NAMESPACE=my-ns RELEASE=my-release ./scripts/bench.sh > bench.md
#
# Optional: SELECTOR (label for kubectl, default app.kubernetes.io/instance), RUNS (default 5),
#           REEL (path to reel binary, default: reel on PATH).
# Needs: hyperfine, kubectl, helm, jq. Results are markdown on stdout.
set -euo pipefail

: "${CONTEXT:?set CONTEXT}" "${NAMESPACE:?set NAMESPACE}" "${RELEASE:?set RELEASE}"
SELECTOR="${SELECTOR:-app.kubernetes.io/instance}"
RUNS="${RUNS:-5}"
REEL="${REEL:-reel}"
K="kubectl --context $CONTEXT -n $NAMESPACE"
H="helm --kube-context $CONTEXT -n $NAMESPACE"
R="$REEL -C $CONTEXT -n $NAMESPACE"
TYPES="all,ingress,configmap,secret,pvc,serviceaccount,pdb,hpa"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

nrel=$($H list --max 0 -q | wc -l | tr -d ' ')
echo "Cluster namespace with **$nrel releases**, release \`<release>\`, $RUNS runs each (after 1 warmup), via [hyperfine](https://github.com/sharkdp/hyperfine)."
echo

bench() { # title, then commands
  local title=$1; shift
  hyperfine -N -i --warmup 1 --runs "$RUNS" --style none --export-json "$TMP/r.json" "$@" >/dev/null 2>&1 || true
  echo "#### $title"
  echo
  echo "| command | mean | ± | peak RAM | vs reel |"
  echo "|---|---:|---:|---:|---:|"
  jq -r --arg rel "$RELEASE" --arg ctx "$CONTEXT" --arg ns "$NAMESPACE" '
    (.results | map(select(.command | test("^\\S*reel ")))[0].summary.time_wall_clock.mean) as $reel
    | .results[]
    | .command |= (gsub($rel; "<release>") | gsub(" --kube-context " + $ctx + " -n " + $ns; "") | gsub(" --context " + $ctx + " -n " + $ns; "") | gsub(" -C " + $ctx + " -n " + $ns; "") | gsub("\\S*/reel "; "reel ") | sub("^sh -c "; "") | gsub("'"; "") | gsub(" +$"; "") | gsub("\\|"; "\\|"))
    | .summary as $s
    | "| `\(.command)` | \($s.time_wall_clock.mean * 1000 | round) ms | \($s.time_wall_clock.stddev * 1000 | round) | \($s.memory_peak_resident.mean / 1048576 | round) MB | \(if $reel then (($s.time_wall_clock.mean / $reel * 10 | round) / 10 | tostring) + "×" else "-" end) |"
  ' "$TMP/r.json"
  echo
}

bench "List releases" \
  "$R ls" \
  "$H list --max 0"

bench "Everything in one release" \
  "$R rel $RELEASE" \
  "env REEL_NO_TOKEN_CACHE=1 $R rel $RELEASE" \
  "$K get $TYPES -l $SELECTOR=$RELEASE" \
  "sh -c '$H get manifest $RELEASE | $K get -f - '"

bench "Pods of a release" \
  "$R pods $RELEASE" \
  "$K get pods -o wide -l $SELECTOR=$RELEASE"

bench "Release status" \
  "$R status $RELEASE" \
  "$H status $RELEASE"

bench "Revision history" \
  "$R hist $RELEASE" \
  "$H history $RELEASE"

bench "Values" \
  "$R vals $RELEASE" \
  "$H get values $RELEASE"

bench "Rendered manifest" \
  "$R man $RELEASE" \
  "$H get manifest $RELEASE"

bench "Startup (no cluster call)" \
  "$REEL --version" \
  "kubectl version --client" \
  "helm version"
