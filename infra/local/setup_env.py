"""Creates .env from .env.example, or adds settings that are missing from it.

Values already in .env are never changed. The signing seed and the key that
seals Microsoft keys are random per computer.
"""

import base64
import os
import pathlib
import secrets

root = pathlib.Path(__file__).resolve().parents[2]
target = root / ".env"


def settings(text):
    lines = (line for line in text.splitlines() if "=" in line and not line.startswith("#"))
    return dict(line.split("=", 1) for line in lines)


current = target.read_text() if target.exists() else ""
have = settings(current)
added = []
for name, value in settings((root / ".env.example").read_text()).items():
    if name in have:
        continue
    if name in ("SCOPE_SIGNING_SEED", "MICROSOFT_TOKEN_KEY"):
        value = base64.b64encode(secrets.token_bytes(32)).decode()
    added.append(f"{name}={value}")

if added:
    if current and not current.endswith("\n"):
        current += "\n"
    descriptor = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(descriptor, "w") as f:
        f.write(current + "\n".join(added) + "\n")
    os.chmod(target, 0o600)
print(f".env ready, {len(added)} settings added")
