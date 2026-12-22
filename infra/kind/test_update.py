"""Uses the app without a pause while its services are being replaced."""
import collections
import pathlib
import sys
import time

from person import Person

asha = Person().sign_in("asha")
matter = asha.call("GET", "/api/core/v1/matters")[1]["matters"][0]["id"]
paths = ["/api/core/v1/me", f"/api/research/v1/matters/{matter}/threads", f"/api/agents/v1/matters/{matter}/chronology-runs"]
answers, stop = collections.Counter(), pathlib.Path("/tmp/update-finished")
stop.unlink(missing_ok=True)
print("started", flush=True)
end = time.time() + 300
while not stop.exists() and time.time() < end:
    for path in paths:
        try:
            answers[asha.call("GET", path)[0]] += 1
        except OSError as error:
            answers[type(error).__name__] += 1
print(f"{sum(answers.values())} requests: {dict(answers)}")
sys.exit(0 if set(answers) == {200} else 1)
