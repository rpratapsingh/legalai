#!/usr/bin/env bash
# Checks the chart on the cluster made by up.sh.
set -uo pipefail
cd "$(dirname "$0")/../.."
export KUBECONFIG=$PWD/data/kind/kubeconfig
out=data/kind/out; mkdir -p "$out"
failed=0
check() { if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1: got $2, want $3"; failed=1; fi; }
person() { kubectl -n deps exec person -- "$@"; }

# Says whether one pod can open a connection: reach <namespace> <pod> <host> <port>
reach() { kubectl -n "$1" exec "$2" -- python -c "
import socket, sys
try: socket.create_connection((sys.argv[1], int(sys.argv[2])), 4).close(); print('open')
except OSError: print('blocked')" "$3" "$4" 2>/dev/null; }
search=$(kubectl -n legalai get deploy search -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="OPENSEARCH_URL")].value}' | sed 's#http://##; s#:.*##')

network() {
  # Each blocked line has an open twin, so a wrong address cannot pass as a block.
  check "the file reader reaches its queue" "$(reach legalai deploy/docproc temporal.deps 7233)" open
  check "the file reader cannot reach the database" "$(reach legalai deploy/docproc postgres.deps 5432)" blocked
  check "the database is there for others" "$(reach deps person postgres.deps 5432)" open
  check "the file reader cannot reach search" "$(reach legalai deploy/docproc "$search" 9200)" blocked
  check "the search index is there for others" "$(reach deps person "$search" 9200)" open
  check "the file reader cannot reach the identity service" "$(reach legalai deploy/docproc core-grpc 9089)" blocked
  check "an outsider cannot reach the identity service" "$(reach deps person core-grpc.legalai 9089)" blocked
  check "an outsider cannot reach core's file jobs" "$(reach deps person core-grpc-files.legalai 9090)" blocked
  check "the file reader cannot reach core's file jobs" "$(reach legalai deploy/docproc core-grpc-files 9090)" blocked
  check "an outsider cannot reach core's door for research" "$(reach deps person core-grpc-activity.legalai 9092)" blocked
  check "the file reader cannot reach core's door for research" "$(reach legalai deploy/docproc core-grpc-activity 9092)" blocked
  check "an outsider cannot reach the model gateway" "$(reach deps person modelgw.legalai 9086)" blocked
  check "an outsider cannot reach the file opener" "$(reach deps person ingest.legalai 9084)" blocked
  check "an outsider cannot reach the service that asks outside" "$(reach deps person outbound.legalai 9093)" blocked
  check "the file reader cannot reach the outside sources" "$(reach legalai deploy/docproc standin.deps 5559)" blocked
  check "the outside sources are there for others" "$(reach deps person standin.deps 5559)" open
  check "the file reader cannot reach the malware scanner" "$(reach legalai deploy/docproc scanner.deps 3310)" blocked
  check "the malware scanner is there for others" "$(reach deps person scanner.deps 3310)" open
  check "an outsider cannot go around the API gateway" "$(reach deps person core-http.legalai 8081)" blocked
  check "the API gateway is open" "$(reach deps person legalai-gateway.envoy-gateway-system 80)" open
}
# A copy that Kubernetes had to start again, and why. Looked at before the update
# too: the update replaces every copy, and the count of its restarts goes with it.
crashed() {
  local list
  list=$(kubectl -n legalai get pods -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.containerStatuses[0].restartCount}{" "}{.status.containerStatuses[0].lastState.terminated.reason}{" "}{.status.containerStatuses[0].lastState.terminated.exitCode}{"\n"}{end}' | awk '$2 > 0')
  check "no service crashed by itself $1" "$(printf '%s' "$list" | grep -c .)" 0
  [ -z "$list" ] || printf '%s\n' "$list" | while read -r p n why; do
    echo "      $p restarted $n times ($why). Its last words:"
    kubectl -n legalai logs "$p" --previous </dev/null | tail -5 | cut -c1-400
  done
}
# The newest scripts, every time.
tar -C infra/local -cf - person.py samples.py checks.py test_signin.py test_firms.py test_people.py test_library.py test_research.py test_upload.py test_chronology.py test_tables.py test_drafts.py test_contracts.py test_proposals.py test_addin.py test_walls.py test_log.py test_deletion.py test_usage.py test_problems.py test_agent.py automatic.py test_dashboard.py test_facts.py test_review.py test_requisitions.py test_answers.py test_asking.py test_saved.py test_plans.py test_documents.py test_skills.py test_twomatters.py test_outside.py test_sharepoint.py test_technical.py test_navigation.py | kubectl -n deps exec -i person -- sh -c 'mkdir -p /tmp/flow && tar -C /tmp/flow -xf -'
# Each says how long it took as it ends, so the log of a run that was cut off still
# tells where. One that hangs is stopped after five minutes, and that is a failure.
flow() {
  local from=$SECONDS code
  person timeout 300 env MUST_PROPOSE=1 python "/tmp/flow/test_$1.py" > "$out/$1.txt" 2>&1; code=$?
  echo $code > "$out/$1.code"
  echo "      flow $1: $((SECONDS - from)) s"
  [ $code = 0 ] || { echo "      flow $1 ended with $code. Its last words:"; tail -5 "$out/$1.txt" | cut -c1-600; }
}

# These do not disturb each other. The next two do, so they take turns.
network > "$out/network.txt" & flow signin & flow research & wait
cat "$out/network.txt"; grep -q FAIL "$out/network.txt" && failed=1
person python /tmp/flow/automatic.py off > /dev/null || failed=1 # each flow looks at its own work only
flow firms
flow people # signs a person out, so nothing else may run
flow library
flow upload
flow chronology
flow tables
flow drafts
flow contracts
flow proposals
flow addin
flow walls
flow log
flow deletion # makes Bilal an admin for a moment
flow usage # sets the firm's limit for a moment
flow problems
flow agent
flow dashboard # switches work by itself on, and off again
flow facts
flow review
flow requisitions
flow answers
flow asking
flow saved
flow plans
flow documents
flow skills
flow twomatters
flow technical
flow outside # allows searches outside, and takes it back
flow sharepoint # connects the firm to the played Microsoft, and takes it back
flow navigation # ends Asha's sessions, so it comes last
for t in signin firms people library research upload chronology tables drafts contracts proposals addin walls log deletion usage problems agent dashboard facts review requisitions answers asking saved plans documents skills twomatters technical outside sharepoint navigation; do
  check "product flow: $t, $(grep -c '^ok' "$out/$t.txt") checks" "$(cat "$out/$t.code")" 0
  grep -E '^FAIL|Error|gave up' "$out/$t.txt" | head -5
done

busy=0
for p in $(kubectl -n legalai get pods -l app=modelgw -o name); do [ "$(kubectl -n legalai logs "$p" | grep -c '"model call"')" -gt 0 ] && busy=$((busy + 1)); done
check "both copies of the model gateway got work" "$busy" 2

crashed "in the flows"

kubectl -n deps exec -i person -- sh -c 'cat > /tmp/test_update.py' < infra/kind/test_update.py
kubectl -n deps exec person -- sh -c 'PYTHONPATH=/tmp/flow python /tmp/test_update.py' > "$out/update.txt" 2>&1 & user=$!
until grep -qE "started|Error" "$out/update.txt" 2>/dev/null; do sleep 0.2; done
kubectl -n legalai rollout restart deployment >/dev/null
kubectl -n legalai wait --for=condition=Available deployment --all --timeout=180s >/dev/null
for d in $(kubectl -n legalai get deploy -o name); do kubectl -n legalai rollout status "$d" --timeout=180s >/dev/null || failed=1; done
kubectl -n deps exec person -- touch /tmp/update-finished
wait $user; code=$?
check "every service replaced while in use: $(grep -hE "requests:|Error" "$out/update.txt" | tail -1)" "$code" 0

crashed "in the update"
exit $failed
