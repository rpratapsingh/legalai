"""Takes reading jobs from Temporal. It knows where a file is, and nothing about
whose it is. It can reach only Temporal and file storage."""

import asyncio
import contextvars
import json
import os
import signal
import sys
import tempfile
import time
from dataclasses import dataclass
from datetime import datetime, UTC
from pathlib import Path

import boto3
from botocore.config import Config
from temporalio import activity
from temporalio.client import Client
from temporalio.converter import PayloadConverter
from temporalio.exceptions import ApplicationError
from temporalio.worker import ActivityInboundInterceptor, ExecuteActivityInput, Interceptor, Worker

from docproc import one, tables

QUEUE = "docproc"
# Numbers only. "again" is tried again, "ended" is a file nobody can read.
COUNTS = {"ok": 0, "again": 0, "ended": 0, "pages": 0}


# The reference of the request that asked for this reading, from the task's
# header, as the Go services set it in libs/go/temporalx/trace.go.
REFERENCE: contextvars.ContextVar[str] = contextvars.ContextVar("reference", default="")


def log(level: str, msg: str, **fields) -> None:
    """One JSON line, shaped like the Go services' lines. Never a file's name or text."""
    line = {"time": datetime.now(UTC).isoformat(), "level": level, "msg": msg, "service": "docproc", **fields}
    if reference := REFERENCE.get():
        line["trace"] = reference
    print(json.dumps(line), flush=True)


def reference(traceparent: str) -> str:
    """The trace's ID from a W3C traceparent such as 00-<32 hex>-<16 hex>-01."""
    parts = traceparent.split("-")
    ok = (
        len(parts) == 4
        and len(parts[1]) == 32
        and all(c in "0123456789abcdef" for c in parts[1])
        and parts[1] != "0" * 32
    )
    return parts[1] if ok else ""


class Carry(Interceptor):
    """Puts the reference from the task's header on every log line of a step."""

    def intercept_activity(self, next: ActivityInboundInterceptor) -> ActivityInboundInterceptor:
        return _Carry(next)


class _Carry(ActivityInboundInterceptor):
    async def execute_activity(self, input: ExecuteActivityInput):
        found = ""
        if (p := input.headers.get("legalai-trace")) is not None:
            try:
                found = reference(PayloadConverter.default.from_payload(p, str))
            except Exception:  # noqa: BLE001 - a bad header must not stop the reading
                found = ""
        token = REFERENCE.set(found)
        try:
            return await super().execute_activity(input)
        finally:
            REFERENCE.reset(token)


def metrics() -> bytes:
    lines = ["# TYPE legalai_files_read_total counter"]
    lines += [f'legalai_files_read_total{{outcome="{o}"}} {COUNTS[o]}' for o in ("ok", "again", "ended")]
    lines += ["# TYPE legalai_file_pages_total counter", f"legalai_file_pages_total {COUNTS['pages']}"]
    return ("\n".join(lines) + "\n").encode()


@dataclass
class Extracted:
    pages: int


def storage():
    keys = {}
    if os.environ.get("S3_ACCESS_KEY"):
        keys = {"aws_access_key_id": os.environ["S3_ACCESS_KEY"], "aws_secret_access_key": os.environ["S3_SECRET_KEY"]}
    path_style = Config(s3={"addressing_style": "path"}) if os.environ.get("S3_ENDPOINT") else None
    return boto3.client(
        "s3",
        endpoint_url=os.environ.get("S3_ENDPOINT") or None,
        region_name=os.environ["S3_REGION"],
        config=path_style,
        **keys,
    )


class Reader:
    def __init__(self) -> None:
        self.s3 = storage()
        self.bucket = os.environ["S3_DOCUMENTS_BUCKET"]

    @activity.defn(name="ExtractText")
    async def extract(self, prefix: str) -> Extracted:
        outcome, pages, began = "again", 0, time.monotonic()
        try:
            done = await self.read(prefix)
            outcome, pages = "ok", done.pages
            COUNTS["pages"] += done.pages
            return done
        except ApplicationError as e:
            outcome = "ended" if e.non_retryable else "again"
            raise
        finally:
            COUNTS[outcome] += 1
            log(
                "INFO" if outcome == "ok" else "WARN",
                "file read",
                outcome=outcome,
                pages=pages,
                ms=int((time.monotonic() - began) * 1000),
            )

    async def read(self, prefix: str) -> Extracted:
        with tempfile.TemporaryDirectory(prefix="docproc-") as folder:
            source, target = Path(folder, "in"), Path(folder, "out.json")
            await asyncio.to_thread(self.s3.download_file, self.bucket, prefix + "original", str(source))
            child = await asyncio.create_subprocess_exec(
                sys.executable,
                "-m",
                "docproc.one",
                str(source),
                str(target),
                # No storage keys or settings reach the process that opens the file.
                env={
                    k: v
                    for k, v in os.environ.items()
                    if k in ("PATH", "HOME", "OCR_ENGINE", "TABLE_MODELS", "LANG", "TMPDIR")
                },
                cwd=Path(__file__).resolve().parents[1],
                stdout=asyncio.subprocess.DEVNULL,
                stderr=asyncio.subprocess.DEVNULL,
                start_new_session=True,
            )
            try:
                while True:
                    activity.heartbeat()
                    try:
                        code = await asyncio.wait_for(asyncio.shield(child.wait()), timeout=5)
                        break
                    except TimeoutError:
                        continue
            finally:
                if child.returncode is None:
                    os.killpg(child.pid, signal.SIGKILL)
                    await child.wait()
            if code == one.PASSWORD:
                raise ApplicationError("password", type="BadFile", non_retryable=True)
            if code == one.DAMAGED:
                raise ApplicationError("damaged", type="BadFile", non_retryable=True)
            if code != 0:
                raise ApplicationError("the reader stopped")  # tried again a few times
            pages = len(json.loads(target.read_text())["pages"])
            await asyncio.to_thread(self.s3.upload_file, str(target), self.bucket, prefix + "text.json")
            return Extracted(pages)


async def health(stop: asyncio.Event) -> None:
    """Answers the cluster's checks, like libs/go/health. Not ready once stopping."""
    if not (address := os.environ.get("HEALTH_ADDR")):
        return

    async def answer(reader, writer):
        line = await reader.readline()
        bad = stop.is_set() and b"/readyz" in line
        writer.write(b"HTTP/1.1 503 Stopping\r\n" if bad else b"HTTP/1.1 200 OK\r\n")
        body = metrics() if b" /metrics " in line else b""
        writer.write(
            b"Content-Type: text/plain; version=0.0.4\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s"
            % (len(body), body)
        )
        await writer.drain()
        writer.close()

    host, port = address.rsplit(":", 1)
    await asyncio.start_server(answer, host or None, int(port))


async def connect(address: str, limit: float = 90, pause: float = 0.25) -> Client:
    """Waits for Temporal while starting, like libs/go/health.Reach. A new copy
    can need a moment before names and network rules work for it."""
    end = asyncio.get_running_loop().time() + limit
    while True:
        try:
            return await Client.connect(address)
        except RuntimeError as error:  # how the client reports a failed connection
            if asyncio.get_running_loop().time() + pause > end:
                raise
            log("WARN", "Temporal is not reachable yet", error=str(error))
        await asyncio.sleep(pause)
        pause = min(pause * 2, 5)


async def main() -> None:
    client = await connect(os.environ["TEMPORAL_ADDR"])
    stop = asyncio.Event()
    for s in (signal.SIGTERM, signal.SIGINT):
        asyncio.get_running_loop().add_signal_handler(s, stop.set)
    async with Worker(
        client,
        task_queue=QUEUE,
        activities=[Reader().extract],
        interceptors=[Carry()],
        max_concurrent_activities=int(os.environ.get("DOCPROC_PARALLEL", "2")),
    ):
        await health(stop)
        if not tables.available():
            log("WARN", "the table models are not here, so tables are read as plain lines")
        log("INFO", "ready")
        await stop.wait()


if __name__ == "__main__":
    asyncio.run(main())
