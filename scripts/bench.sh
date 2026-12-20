#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export KUBECONFIG="$PWD/.lab/config"
test "$(kubectl config current-context)" = kind-streamgo
out=".lab/$(date -u +%Y%m%dT%H%M%S)"
mkdir -p "$out"
echo "Results in $out"
go build -o .lab/load ./cmd/load
kubectl get pods >"$out/before.log"
(
 while :; do
  date -u +%T
  kubectl get hpa --no-headers || true
  kubectl top pods -l app=streamgo --no-headers || true
  sleep 9
 done
) >"$out/replicas.log" 2>&1 &
watcher=$!
trap 'kill "$watcher" 2>/dev/null || true' EXIT
.lab/load -rate 500 -sec 300 2>"$out/steady.csv" | tee "$out/steady.log"
kubectl describe hpa streamgo >"$out/hpa-steady.log"
sleep 10
.lab/load -rate 1300 -sec 60 2>"$out/peak.csv" | tee "$out/peak.log" || echo "Check errors in peak.log"
kubectl describe hpa streamgo >"$out/hpa-peak.log"
for mode in off on on off; do
 .lab/load -path "/summary?cache=$mode" -rate 150 -sec 8 2>>"$out/cache.csv" | tee -a "$out/cache.log"
done
kubectl get pods -l app=streamgo >"$out/repeat-pods.log"
.lab/load -rate 1300 -sec 60 2>"$out/repeat.csv" | tee "$out/repeat.log" || echo "Check errors in repeat.log"
for mode in off on on off; do
 .lab/load -path "/summary?cache=$mode" -rate 500 -sec 8 2>>"$out/cache500.csv" | tee -a "$out/cache500.log"
done
