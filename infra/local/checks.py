"""Shared by the flow tests: say what passed, wait, and kill a service."""

import json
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


def keep(person, matter, ask, result, paragraphs):
    """Adds one answer to the file that ANSWERS_FILE names, for a person to read."""
    if not (path := os.environ.get("ANSWERS_FILE")):
        return
    law, files = "/api/research/v1/passages/", f"/api/research/v1/matters/{matter}/file-passages/"
    shown = []
    for p in paragraphs:
        sources = []
        for s in p.get("sources") or []:
            code, near = person.call("GET", (files if s["kind"] == "file" else law) + s["passageId"])
            text = [n["text"] for n in near["passages"] if n["id"] == s["passageId"]] if code == 200 else []
            sources.append({"title": s["title"], "text": " ".join(text)})
        shown.append({"text": p["text"], "warning": p.get("warning", ""), "sources": sources})
    with open(path, "a") as out:
        out.write(json.dumps({"ask": ask, "result": result, "paragraphs": shown}) + "\n")


def crash(name):
    """Kills a service without warning, on this computer or in the cluster."""
    if "KUBERNETES_SERVICE_HOST" not in os.environ:
        subprocess.run([sys.executable, "dev.py", "crash", name], check=True)
        return
    account = pathlib.Path("/var/run/secrets/kubernetes.io/serviceaccount")
    trust = ssl.create_default_context(cafile=str(account / "ca.crt"))
    for app in {"agents": ("agents", "agents-worker")}.get(name, (name,)):
        url = f"https://kubernetes.default.svc/api/v1/namespaces/legalai/pods?labelSelector=app%3D{app}&gracePeriodSeconds=0"
        request = urllib.request.Request(
            url, method="DELETE", headers={"Authorization": "Bearer " + (account / "token").read_text()}
        )
        urllib.request.urlopen(request, timeout=15, context=trust).close()


def back(person, path):
    """Waits until a service that was killed answers every time, not just once."""
    good, end = 0, time.time() + 120
    while good < 8:
        if time.time() > end:
            sys.exit(f"gave up waiting for {path}")
        try:
            good = good + 1 if person.call("GET", path)[0] == 200 else 0
        except OSError:
            good = 0
        time.sleep(0.25)


def finish():
    print(f"\n{len(failures)} failed")
    sys.exit(1 if failures else 0)
