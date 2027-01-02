"""Builds and runs every service. Ctrl-C stops them all; so does any one failing.

`dev.py restart research web` rebuilds and restarts only those.
`dev.py crash docproc` kills one without warning and starts it again, to test recovery.
"""

import hashlib
import json
import os
import pathlib
import signal
import socket
import subprocess
import sys
import time

root = pathlib.Path(__file__).resolve().parents[2]
os.chdir(root)
wish, own_pid = root / "data/logs/restart", root / "data/logs/dev.pid"
if sys.argv[1:2] in (["restart"], ["crash"]):
    wish.write_text(" ".join(sys.argv[1:]))
    os.kill(int(own_pid.read_text()), signal.SIGHUP)
    while wish.exists():
        time.sleep(0.1)
    sys.exit((root / "data/logs/restart.result").read_text() != "ok")
subprocess.run([sys.executable, "infra/local/setup_env.py"], check=True)
env = dict(os.environ)
for line in pathlib.Path(".env").read_text().splitlines():
    if "=" in line and not line.startswith("#"):
        name, value = line.split("=", 1)
        if name not in os.environ or name not in (
            "MODEL_PROFILE",
            "REQUESTS_PER_MINUTE",
        ):  # these two can be set for one run
            env[name] = value.split(" #")[0].strip()

# LOAD_DB=legalai_load serves the invented firm of infra/load/firm instead of the
# local firms. Only the database name changes; the law library stays where it is.
if load := os.environ.get("LOAD_DB"):
    if load != "legalai_load":
        sys.exit("LOAD_DB can only be legalai_load")
    for name, value in env.items():
        if name.endswith("_URL") and name != "CORPUS_DB_URL" and "/legalai?" in value:
            env[name] = value.replace("/legalai?", f"/{load}?")
    print(f"*** serving the invented load firm in {load}, not your local firms ***", flush=True)

if env["MODEL_PROFILE"] == "claude-trial":
    env |= {"ANSWER_SOURCES": "8", "TASK_SOURCES": "0"}  # as many passages as Claude gets in the product
    print("*** the Claude trial: invented papers and public law only ***", flush=True)
env.setdefault("BRIEF_AFTER", "1m")  # one person at one computer: go over a matter sooner

# With the observe kit running (make observe), every request's trace goes to Jaeger.
with socket.socket() as probe:
    probe.settimeout(0.2)
    if probe.connect_ex(("127.0.0.1", 4318)) == 0:
        env.setdefault("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
        env.setdefault("OTEL_TRACES_SAMPLER_ARG", "1")  # keep every trace here, not 1 in 10
        print("traces go to Jaeger: http://127.0.0.1:16686", flush=True)

# Stand-ins for Microsoft's and Google's logins, so their buttons work here.
logins = json.loads(env.get("SIGNIN_PROVIDERS") or "[]")
if not {"microsoft", "google"} & {p["name"] for p in logins}:
    logins += [
        {
            "name": "microsoft",
            "issuer": "http://127.0.0.1:5558/organizations/v2.0",
            "clientId": "legalai",
            "clientSecret": "local-only",
        },
        {
            "name": "google",
            "issuer": "http://127.0.0.1:5558/google",
            "clientId": "legalai",
            "clientSecret": "local-only",
        },
    ]
    env["SIGNIN_PROVIDERS"] = json.dumps(logins)

SERVICES = {
    "logins": (["bin/logins"], "127.0.0.1:5558"),
    "modelgw": (["bin/modelgw"], env["MODELGW_ADDR"]),
    "corpus": (["bin/corpus", "serve"], env["CORPUS_ADDR"]),
    "core": (["bin/core"], env["CORE_ADDR"]),
    "research": (["bin/research"], env["RESEARCH_ADDR"]),
    "search": (["bin/search"], env["SEARCH_ADDR"]),
    "ingest": (["bin/ingest"], env["INGEST_ADDR"]),
    "docproc": (
        ["services/docproc/.venv/bin/python", "-m", "docproc.worker"],
        None,
    ),  # waits for work and listens on nothing
    "agents": (["bin/agents"], env["AGENTS_ADDR"]),
    "web": (["pnpm", "--dir", "apps/web", "dev"], "127.0.0.1:5173"),
    "word-addin": (["pnpm", "--dir", "apps/word-addin", "dev"], "127.0.0.1:5174"),  # with a stand-in for Word
    "standin": (["bin/standin"], "127.0.0.1:5559"),  # plays Indian Kanoon, an official site, a court and Microsoft
    "outbound": (["bin/outbound"], env["OUTBOUND_ADDR"]),
}
GO = [name for name in SERVICES if name not in ("web", "word-addin", "docproc")]
FOLDER = {"docproc": "services/docproc"}
MADE_AT = {"logins": "./infra/local/logins", "standin": "./services/outbound/cmd/standin"}


def listening(address):
    host, port = address.rsplit(":", 1)
    with socket.socket() as s:
        s.settimeout(0.3)
        return s.connect_ex((host, int(port))) == 0


busy = [name for name, (_, address) in SERVICES.items() if address and listening(address)]
if busy:
    sys.exit(f"already running: {', '.join(busy)}. Stop them first.")
MIGRATES = ("core", "corpus", "research", "search", "agents", "modelgw")


def build(names):
    subprocess.run(
        [
            "go",
            "build",
            "-o",
            "bin/",
            *(MADE_AT.get(n, f"./services/{n}/cmd/{n}") for n in names),
        ],
        check=True,
    )


build(GO)
for step in (
    ["bin/core", "migrate"],
    ["bin/core", "seed-local"],
    ["bin/corpus", "migrate"],
    ["bin/research", "migrate"],
    ["bin/search", "migrate"],
    ["bin/agents", "migrate"],
    ["bin/modelgw", "migrate"],
    ["services/docproc/.venv/bin/python", "infra/local/buckets.py"],
):
    subprocess.run(step, env=env, check=True)
key = subprocess.run(["bin/core", "public-key"], env=env, check=True, capture_output=True, text=True)
env["SCOPE_PUBLIC_KEY"] = key.stdout.strip()

logs = root / "data" / "logs"
logs.mkdir(parents=True, exist_ok=True)
(logs / "profile").write_text(env["MODEL_PROFILE"])  # for the scripts that score
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
running = {}


def start(name):
    command = SERVICES[name][0]
    command = [str(root / command[0]) if "/" in command[0] else command[0], *command[1:]]
    own = env | {"HEALTH_ADDR": f"127.0.0.1:{9101 + list(SERVICES).index(name)}"}  # /metrics and /livez
    # A group of its own: pnpm starts vite as a child, and stopping pnpm alone left vite running.
    running[name] = subprocess.Popen(
        command,
        env=own,
        cwd=FOLDER.get(name, "."),
        stdout=open(logs / f"{name}.log", "a"),
        stderr=subprocess.STDOUT,
        start_new_session=True,
    )


def stop(name, how=signal.SIGTERM):
    """Stops a service with everything it started, and waits for it."""
    p = running[name]
    try:
        os.killpg(p.pid, how)
    except ProcessLookupError:
        pass
    try:
        p.wait(timeout=10)
    except subprocess.TimeoutExpired:
        os.killpg(p.pid, signal.SIGKILL)
        p.wait()


def restart(*_):
    """A failed build leaves the running service alone."""
    result = "failed"
    try:
        how, *names = wish.read_text().split()
        assert names and all(n in SERVICES for n in names), f"choose from {list(SERVICES)}"
        if go := [n for n in names if n in GO and how == "restart"]:
            build(go)
        for n in names:
            if n in MIGRATES and how == "restart":
                subprocess.run([f"bin/{n}", "migrate"], env=env, check=True)
        for n in names:
            stop(n, signal.SIGKILL if how == "crash" else signal.SIGTERM)
            start(n)
            while SERVICES[n][1] and not listening(SERVICES[n][1]) and running[n].poll() is None:
                time.sleep(0.05)
        print(how, *names, flush=True)
        result = "ok"
    except Exception as error:  # noqa: BLE001
        print("restart failed:", error, flush=True)
    (logs / "restart.result").write_text(result)
    wish.unlink(missing_ok=True)


def reload_gateway():
    """Envoy reads its config only when it starts, so a pulled change waits for a restart.

    The hash of the config the gateway was last started with is kept in data/logs.
    """
    config = root / "infra/local/envoy/envoy.yaml"
    seen = logs / "gateway-config.sha256"
    now = hashlib.sha256(config.read_bytes()).hexdigest()
    if seen.exists() and seen.read_text() == now:
        return
    compose = ["docker-compose", "-f", "infra/local/compose.yaml"]
    try:
        up = subprocess.run([*compose, "ps", "-q", "gateway"], capture_output=True, text=True)
    except FileNotFoundError:
        return  # no docker-compose here
    if up.returncode != 0 or not up.stdout.strip():
        return  # not running: `make up` starts it with this config
    subprocess.run([*compose, "restart", "gateway"], check=True, capture_output=True)
    seen.write_text(now)
    print("gateway restarted with its new config", flush=True)


reload_gateway()
own_pid.write_text(str(os.getpid()))
wish.unlink(missing_ok=True)
signal.signal(signal.SIGHUP, restart)
for name in SERVICES:
    (logs / f"{name}.log").write_text("")
try:
    for name in SERVICES:
        start(name)
    give_up = time.time() + 30
    while not all(listening(address) for _, address in SERVICES.values() if address):
        if time.time() > give_up or any(p.poll() is not None for p in running.values()):
            break
        time.sleep(0.1)
    else:
        print("ready: open http://127.0.0.1:8080 (logs are in data/logs)", flush=True)
    while all(p.poll() is None for p in running.values()):
        time.sleep(0.5)
    stopped = [n for n, p in running.items() if p.poll() is not None]
    sys.exit(f"stopped: {', '.join(stopped)}. See data/logs.")
except KeyboardInterrupt:
    pass
finally:
    # Ctrl-C reaches only this script now that each service has a group of its own.
    for name in running:
        stop(name)
