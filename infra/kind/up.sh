#!/usr/bin/env bash
# Installs the chart on a throwaway cluster. Needs `make up` and `make images`.
# It keeps its own kubeconfig, so your other clusters are never touched.
# UP_PART=base makes only the cluster and its helpers, which need no image of
# ours, so CI runs it while the images build. UP_PART=rest does the remainder.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p data/kind
export KUBECONFIG=$PWD/data/kind/kubeconfig
# A full disk turns the local search index read-only, so stop before that.
free=$(docker run --rm --entrypoint df temporalio/temporal:1.11.0 -Pk / | awk 'NR==2{print int($4/1048576)}')
part=${UP_PART:-all}
SERVICES="agents core corpus ingest modelgw outbound research search standin docproc"

if [ "$part" != rest ]; then
if [ "$free" -lt 12 ]; then echo "only ${free} GB is free in the container engine, and this needs 12"; exit 1; fi

if ! kind get clusters 2>/dev/null | grep -qx legalai; then
  kind create cluster --name legalai --kubeconfig "$KUBECONFIG" --wait 120s
fi
helm upgrade --install gateway oci://docker.io/envoyproxy/gateway-helm --version v1.10.1 -n envoy-gateway-system --create-namespace --wait --timeout 5m >/dev/null
for ns in legalai deps; do kubectl create namespace $ns --dry-run=client -o yaml | kubectl apply -f - >/dev/null; done
config() { kubectl create configmap "$@" -n deps --dry-run=client -o yaml | kubectl apply -f - >/dev/null; }
config roles --from-file=infra/local/postgres/01-roles.sql
config s3 --from-file=infra/local/seaweedfs/s3.json
sed -e 's#http://127.0.0.1:5556/dex#http://signin.deps:5556/dex#' -e 's#http://127.0.0.1:8080/#http://legalai-gateway.envoy-gateway-system/#' infra/local/dex/config.yaml > data/kind/dex.yaml
config signin --from-file=config.yaml=data/kind/dex.yaml
sed -e 's#http://127.0.0.1:5557/dex#http://signin-north.deps:5556/dex#' -e 's#0.0.0.0:5557#0.0.0.0:5556#' -e 's#http://127.0.0.1:8080/#http://legalai-gateway.envoy-gateway-system/#' infra/local/dex/north.yaml > data/kind/dex-north.yaml
config signin-north --from-file=config.yaml=data/kind/dex-north.yaml
config flow --from-file=infra/local/person.py --from-file=infra/local/samples.py --from-file=infra/local/checks.py --from-file=infra/local/buckets.py $(for t in infra/local/test_*.py; do echo --from-file=$t; done)
# The full virus list needs about 1 GB. A small container engine gets the same
# scanner with a list of one: the fingerprint of the harmless EICAR test text.
config scanner --from-file=infra/local/scanner/clamd.conf
if [ "$(docker info -f '{{.MemTotal}}')" -lt 10000000000 ]; then
  echo "the container engine is small, so the scanner knows only the test file"
  { cat infra/local/scanner/clamd.conf; echo "DatabaseDirectory /etc/scanner"; } > data/kind/clamd.conf
  echo "44d88612fea8a8f36de82e1278abb02f:68:Eicar-Test" > data/kind/eicar.hdb
  config scanner --from-file=data/kind/clamd.conf --from-file=data/kind/eicar.hdb
fi
# Everything but the person pod, which needs one of our images.
kubectl apply -f infra/kind/deps.yaml -l 'image!=ours' >/dev/null
kubectl -n deps wait --for=condition=Available deployment --all --timeout=300s >/dev/null

# The signing seed is made here and lives only in this cluster.
if ! kubectl -n legalai get secret legalai >/dev/null 2>&1; then
  db() { echo "postgres://$1:local-only@postgres.deps:5432/legalai?sslmode=disable"; }
  args=(--from-literal=SCOPE_SIGNING_SEED="$(openssl rand -base64 32)" --from-literal=OIDC_CLIENT_SECRET=local-only
        --from-literal=SIGNIN_PROVIDERS='[{"name":"north","issuer":"http://signin-north.deps:5556/dex","clientId":"legalai-north","clientSecret":"local-only"}]'
        --from-literal=INDIAN_KANOON_TOKEN=stand-in --from-literal=MICROSOFT_TOKEN_KEY="$(openssl rand -base64 32)"
        --from-literal=S3_ACCESS_KEY=local --from-literal=S3_SECRET_KEY=local-only
        --from-literal=DB_MIGRATE_URL="$(db migrator)" --from-literal=DB_WRITE_URL="$(db app_core)" --from-literal=DB_READ_URL="$(db app_core)" --from-literal=CORPUS_DB_URL="$(db app_corpus)")
  for s in research agents search modelgw; do
    S=$(echo $s | tr a-z A-Z)
    args+=(--from-literal="${S}_DB_WRITE_URL=$(db app_$s)" --from-literal="${S}_DB_READ_URL=$(db app_$s)")
  done
  kubectl -n legalai create secret generic legalai "${args[@]}" >/dev/null
fi
fi
[ "$part" = base ] && exit 0

# All images load at once; each waits only for its own copy into the node.
loads=()
for s in $SERVICES; do kind load docker-image "legalai/$s:dev" --name legalai >/dev/null & loads+=($!); done
for p in "${loads[@]}"; do wait "$p"; done
kubectl apply -f infra/kind/deps.yaml >/dev/null
kubectl -n deps wait --for=condition=Ready pod/person pod/standin --timeout=120s >/dev/null
# Only OpenSearch is shared with the local stack, under its own index names.
docker network connect legalai_default legalai-control-plane 2>/dev/null || true
search=$(docker inspect -f '{{(index .NetworkSettings.Networks "legalai_default").IPAddress}}' "$(docker ps -qf name=opensearch)")
seed=$(kubectl -n legalai get secret legalai -o jsonpath='{.data.SCOPE_SIGNING_SEED}' | base64 -d)
public=$(docker run --rm -e SCOPE_SIGNING_SEED="$seed" legalai/core:dev public-key)

fresh=0; helm status legalai -n legalai >/dev/null 2>&1 || fresh=1
helm upgrade --install legalai infra/helm/legalai -n legalai -f infra/kind/values.yaml --timeout 5m --wait \
  --set-string settings.SCOPE_PUBLIC_KEY="$public" --set settings.OPENSEARCH_URL="http://$search:9200" --set "outside.opensearch.cidrs={$search/32}" "$@" >/dev/null
kubectl -n deps exec person -- python buckets.py
kubectl -n legalai run seed --rm -i --quiet --restart=Never --image=legalai/core:dev --image-pull-policy=Never --overrides='{"spec":{"containers":[{"name":"seed","image":"legalai/core:dev","imagePullPolicy":"Never","args":["seed-local"],"env":[{"name":"LEGALAI_ENV","value":"local"},{"name":"DB_MIGRATE_URL","valueFrom":{"secretKeyRef":{"name":"legalai","key":"DB_MIGRATE_URL"}}}]}]}}'
# The tag never changes here, so copies from an earlier install must be told to
# take the new image. A first install already runs it.
[ "$fresh" = 1 ] || kubectl -n legalai rollout restart deployment >/dev/null
for d in $(kubectl -n legalai get deploy -o name); do kubectl -n legalai rollout status "$d" --timeout=180s >/dev/null; done
kubectl -n legalai wait --for=condition=Available deployment --all --timeout=180s >/dev/null
kubectl wait -n legalai --for=condition=Programmed gateway/legalai --timeout=60s >/dev/null || true
echo "the chart is installed and every service is ready"
