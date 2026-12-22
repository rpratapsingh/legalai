"""Reads one file and stops. A hostile file can harm only this process.

Usage: python -m docproc.one <input> <output>
Exit codes: 0 read, 3 needs a password, 4 damaged.
"""

import json
import resource
import sys
from pathlib import Path

PASSWORD, DAMAGED = 3, 4
CPU_SECONDS = 11 * 3600


def main(source: str, target: str) -> int:
    resource.setrlimit(resource.RLIMIT_CPU, (CPU_SECONDS, CPU_SECONDS))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))  # a crash must not write the file's text to disk
    data = Path(source).read_bytes()
    try:
        if data.startswith(b"PK\x03\x04"):
            from docproc import word

            doc = word.extract(data)
        else:
            from docproc import extract

            doc = extract.extract(data)
    except Exception as error:  # noqa: BLE001 - libraries raise many kinds
        # The message may quote the file, so only the kind is printed.
        print(type(error).__name__, file=sys.stderr)
        return PASSWORD if "password" in str(error).lower() else DAMAGED
    Path(target).write_text(json.dumps(doc, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:3]))
