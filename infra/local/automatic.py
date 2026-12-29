"""Switches the work legalAI does by itself after files are added, for the flows.

Most flows look at one piece of work at a time, so they run with it off; the
flows about it switch it on for themselves. `python3 automatic.py on` puts it back.
"""

import sys

from person import Person

want = sys.argv[1:] == ["on"]
code, _ = Person().sign_in("admin").call("PUT", "/api/core/v1/automatic-work", {"on": want})
print(f"automatic work {'on' if want else 'off'}" if code == 204 else f"could not switch it: {code}")
sys.exit(0 if code == 204 else 1)
