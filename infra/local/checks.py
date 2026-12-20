"""Shared by the flow tests: say what passed, wait, and kill a service."""
import os
import pathlib
import ssl
import subprocess
import sys
import time
import urllib.request

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


def wait(what, look, seconds=240):
    end = time.time() + seconds
    while time.time() < end:
        if (found := look()) is not None:
            return found
        time.sleep(0.3)
    sys.exit(f"gave up waiting for {what}")


def crash(name):
    """Kills a service without warning, on this computer or in the cluster."""
    if "KUBERNETES_SERVICE_HOST" not in os.environ:
        subprocess.run([sys.executable, "dev.py", "crash", name], check=True)
        return
    account = pathlib.Path("/var/run/secrets/kubernetes.io/serviceaccount")
    trust = ssl.create_default_context(cafile=str(account / "ca.crt"))
    for app in {"agents": ("agents", "agents-worker")}.get(name, (name,)):
        url = f"https://kubernetes.default.svc/api/v1/namespaces/legalai/pods?labelSelector=app%3D{app}&gracePeriodSeconds=0"
        request = urllib.request.Request(url, method="DELETE", headers={"Authorization": "Bearer " + (account / "token").read_text()})
        urllib.request.urlopen(request, timeout=15, context=trust).close()


def finish():
    print(f"\n{len(failures)} failed")
    sys.exit(1 if failures else 0)
