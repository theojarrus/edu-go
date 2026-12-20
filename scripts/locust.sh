#!/usr/bin/env bash
# Standalone service, own temporary Redis, no load on the Kubernetes API.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p .lab
go build -o .lab/api .
docker run --name streamgo-locust-redis --rm -d -p 127.0.0.1:16379:6379 -e ALLOW_EMPTY_PASSWORD=yes bitnamilegacy/redis:8.0.3-debian-12-r1
REDIS_ADDR=127.0.0.1:16379 .lab/api >.lab/local.log 2>&1 &
api=$!
trap 'kill "$api" 2>/dev/null || true; docker stop streamgo-locust-redis' EXIT
sleep 3
kill -0 "$api"
curl -sf http://127.0.0.1:8080/ready
locust -f locustfile.py --headless -H http://127.0.0.1:8080 -u 50 -r 100 -t 60s --csv .lab/locust --only-summary
