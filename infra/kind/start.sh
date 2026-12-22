#!/usr/bin/env bash
# What CI does before the cluster tests, with the slow parts side by side: the
# search index starts and the images build while the cluster and its helpers
# come up. Then the images load and the chart is installed, as `make
# cluster-up` would.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p data/kind
logs=data/kind
docker compose -f infra/local/compose.yaml up -d --wait opensearch > $logs/search.log 2>&1 & search=$!
make images > $logs/images.log 2>&1 & images=$!
UP_PART=base infra/kind/up.sh
wait $search || { cat $logs/search.log; echo "the search index did not start"; exit 1; }
wait $images || { tail -60 $logs/images.log; echo "an image did not build"; exit 1; }
UP_PART=rest infra/kind/up.sh
