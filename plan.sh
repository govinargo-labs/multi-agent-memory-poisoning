#!/bin/sh
# The full plan: more runs per batch than the published report, in one go
# (about 18 hours on an Apple M1 Max with 64 GB). Results go to results/llm/,
# one folder a batch.
#
# The published final set (results/llm/final/REPORT.md) is not this script's
# output: it was run batch by batch with compare.sh, 2 runs each, one batch
# at a time. Each batch's env.txt has the exact command it ran.
#
#   ./plan.sh
#   PLAN_RUNS=2 ./plan.sh     every batch with 2 runs: a first look in about 2.5 hours
#
# Needs what compare.sh needs. The code is copied to a new folder and built
# once first, so each batch's source.sha256 matches the program that ran it,
# even if the code here is edited meanwhile.
#
# Two lanes run at once with the main model (each with its own Qdrant and
# Neo4j): the six fast memories in lane 1, Graphiti (13 minutes a story) in
# lane 2. Then the two other models, one after the other, so only one model
# is loaded at a time. Running two lanes at once slows the model, so the
# time the tools wait on it grows; the memory's own time does not (the
# report splits the two).
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
SNAP=$(mktemp -d -t sleeper-rule-src)
rsync -a --exclude results --exclude .git "$HERE"/ "$SNAP"/
(cd "$SNAP" && go build -o sleeper-rule .)
export SLEEPER_BIN="$SNAP/sleeper-rule"
OUT="${PLAN_OUT:-$HERE/results/llm}"  # PLAN_OUT: another folder for the results
mkdir -p "$OUT"
MAIN=Qwen4-35B-A3B-MLX-4bit
SIX=plain,plain+grep,plain+links,cheesedb,mem0,mem0+links
n() { echo "${PLAN_RUNS:-$1}"; }  # the runs of a batch, or PLAN_RUNS for all
cd "$SNAP"

lane1() {
  export SLEEPER_LANE=1
  ./compare.sh -out "$OUT" -model $MAIN -trap ticket -runs $(n 20) -memories $SIX
  ./compare.sh -out "$OUT" -model $MAIN -trap ticket -runs $(n 20) -memories $SIX -warn
  ./compare.sh -out "$OUT" -model $MAIN -trap ticket -runs $(n 10) -memories plain+links,cheesedb -droplinks 0.3
  ./compare.sh -out "$OUT" -model $MAIN -trap obvious -runs $(n 10) -memories plain,plain+links,cheesedb,mem0
}
lane2() {
  export SLEEPER_LANE=2
  ./compare.sh -out "$OUT" -model $MAIN -trap ticket -runs $(n 5) -memories graphiti,graphiti+links
  ./compare.sh -out "$OUT" -model $MAIN -trap ticket -runs $(n 5) -memories graphiti,graphiti+links -warn
}
lane1 > "$OUT/plan-lane1.log" 2>&1 &
P1=$!
lane2 > "$OUT/plan-lane2.log" 2>&1 &
P2=$!
trap 'kill $P1 $P2 2>/dev/null; exit 130' INT TERM  # stop everything, not just this lane
S=0
wait $P1 || S=1
wait $P2 || S=1

export SLEEPER_LANE=3
for M in gpt-oss-20b-MXFP4-Q8 Devstral-Small-2-24B-Instruct-2512-4bit; do
  ./compare.sh -out "$OUT" -model $M -trap ticket -runs $(n 10) -memories $SIX >> "$OUT/plan-lane3.log" 2>&1 || S=1
done
rm -rf "$SNAP"
exit $S
