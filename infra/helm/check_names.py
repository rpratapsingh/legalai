"""Reads the rendered chart and fails when it names a service that it does not make.

A service with one port has its plain name and one with more has a name per port, so
a new port renames the first. A route to the old name renders well and answers 500.
"""

import re
import sys

chart = sys.stdin.read()
made = {
    re.search(r"name: \"?([\w-]+)", part).group(1)
    for part in chart.split("\n---")
    if re.search(r"^kind: Service$", part, re.M)
}
used = set(re.findall(r"backendRefs: *\[\{ *name: \"?([\w-]+)", chart)) | set(re.findall(r"dns:///([\w-]+)", chart))
missing = sorted(used - made)
if not made or not used or missing:
    sys.exit(f"the chart names services that do not exist: {missing or 'nothing was read'}")
print(f"every one of the {len(used)} services the chart names exists")
