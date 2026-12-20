#!/usr/bin/env bash
# Build a disposable cluster without changing the default kubectl context.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p .lab
export KUBECONFIG="$PWD/.lab/config"
if kind get clusters | grep -Fxq streamgo; then
  echo 'Cluster streamgo already exists. To use it, run kind get kubeconfig --name streamgo > .lab/config'
  exit 1
fi
go test ./...
GOOS=linux GOARCH="$(go env GOARCH)" CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" -o streamgo .
docker build --provenance=false -t streamgo:1 .
kind create cluster --name streamgo --image kindest/node:v1.34.0 --config k8s/kind.yaml --kubeconfig "$KUBECONFIG"
kind load docker-image --name streamgo streamgo:1
kubectl apply -f k8s/metrics-server.yaml
helm install redis oci://registry-1.docker.io/bitnamicharts/redis --version 21.2.13 -f k8s/redis.yaml --wait
helm install edge nginx-ingress --repo https://helm.nginx.com/stable --version 2.2.2 -f k8s/nginx.yaml --wait
helm install mon prometheus --repo https://prometheus-community.github.io/helm-charts --version 27.39.0 -f k8s/prometheus.yaml --wait
kubectl create configmap dashboards --from-file=dashboards --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f k8s/grafana.yaml
kubectl apply -f k8s/app.yaml -f k8s/hpa.yaml
kubectl rollout status deployment/streamgo --timeout=180s
kubectl rollout status deployment/grafana --timeout=180s
kubectl get pods
curl -fsS --retry 10 --retry-all-errors --retry-delay 2 -H 'Host: streamgo.local' http://127.0.0.1:18080/metrics -o /dev/null
