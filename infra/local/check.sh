#!/usr/bin/env bash
# Proves each local service really answers, not only that its container runs.
set -uo pipefail
fail=0
try() { if out=$("${@:2}" 2>&1); then echo "ok    $1"; else echo "FAIL  $1: ${out:0:200}"; fail=1; fi; }
C="docker-compose -f infra/local/compose.yaml"
try postgres   $C exec -T postgres psql -U postgres -d legalai -tAc "select 1"
try opensearch curl -fsS http://127.0.0.1:9200/_cluster/health
try valkey     $C exec -T valkey valkey-cli ping
try temporal   $C exec -T temporal temporal operator cluster health
try signin     curl -fsS http://127.0.0.1:5556/dex/.well-known/openid-configuration
code=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8333/); [[ $code =~ ^(200|403)$ ]] && echo "ok    s3" || { echo "FAIL  s3: HTTP $code"; fail=1; }
# With no valid session (or core not running) the gateway must refuse, never allow.
code=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/core/v1/projects); [[ $code =~ ^(401|403)$ ]] && echo "ok    gateway refuses without a session" || { echo "FAIL  gateway: HTTP $code"; fail=1; }
exit $fail
