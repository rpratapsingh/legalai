"""Deletes every firm's data on this computer and leaves empty firm tables behind.

The renames of docs/glossary.md change the migration files themselves, so a
database made from the old ones has to be made again. This removes the five firm
schemas (core, research, agents, search, modelgw) with all their rows, the firm
search index, the stored firm files and the open long tasks. The law library,
its index and the judgments stay. `make dev` then makes the tables again and adds
the sample firms and people.

Run it only on this computer, with the app stopped: make reset-firms CONFIRM=yes
"""

import os
import pathlib
import socket
import subprocess
import sys
import urllib.request

import boto3
from botocore.config import Config

SCHEMAS = ("core", "research", "agents", "search", "modelgw")
root = pathlib.Path(__file__).resolve().parents[2]


def settings():
    out = {}
    for line in (root / ".env").read_text().splitlines():
        if "=" in line and not line.startswith("#"):
            name, value = line.split("=", 1)
            out[name] = value.split(" #")[0].strip()
    return out


def running(address):
    host, port = address.rsplit(":", 1)
    with socket.socket() as s:
        s.settimeout(0.3)
        return s.connect_ex((host, int(port))) == 0


def sql(q):
    subprocess.run(
        [
            "docker",
            "exec",
            "-i",
            "legalai-postgres-1",
            "psql",
            "-U",
            "postgres",
            "-d",
            "legalai",
            "-v",
            "ON_ERROR_STOP=1",
            "-q",
        ],
        input=q,
        text=True,
        check=True,
    )


def main():
    if os.environ.get("CONFIRM") != "yes":
        sys.exit(
            "This deletes every firm's matters, files and work on this computer. Run: make reset-firms CONFIRM=yes"
        )
    env = settings()
    if "amazonaws.com" in env.get("S3_ENDPOINT", "") or not env.get("DB_MIGRATE_URL", "").startswith(
        "postgres://migrator:local-only@127.0.0.1"
    ):
        sys.exit("These settings do not point at this computer. Nothing was deleted.")
    if busy := [a for a in (env["CORE_ADDR"], env["AGENTS_ADDR"], env["MODELGW_ADDR"]) if running(a)]:
        sys.exit(f"The app is running ({', '.join(busy)}). Stop make dev first.")

    # The schemas go with everything in them, and come back empty, owned and granted as in postgres/01-roles.sql.
    drops = "".join(
        f"DROP SCHEMA IF EXISTS {s} CASCADE; CREATE SCHEMA {s} AUTHORIZATION migrator; GRANT USAGE ON SCHEMA {s} TO app_{s};\n"
        for s in SCHEMAS
    )
    sql(drops)
    print("firm tables: emptied")

    req = urllib.request.Request(f"{env['OPENSEARCH_URL']}/{env['FIRM_INDEX']}", method="DELETE")
    try:
        urllib.request.urlopen(req, timeout=30)
        print(f"search index {env['FIRM_INDEX']}: deleted")
    except urllib.error.HTTPError as e:
        if e.code != 404:
            raise
        print(f"search index {env['FIRM_INDEX']}: was not there")

    s3 = boto3.client(
        "s3",
        endpoint_url=env["S3_ENDPOINT"],
        region_name=env["S3_REGION"],
        config=Config(s3={"addressing_style": "path"}),
        aws_access_key_id=env["S3_ACCESS_KEY"],
        aws_secret_access_key=env["S3_SECRET_KEY"],
    )
    for bucket in (env["S3_QUARANTINE_BUCKET"], env["S3_DOCUMENTS_BUCKET"]):
        gone = 0
        for page in s3.get_paginator("list_objects_v2").paginate(Bucket=bucket):
            keys = [{"Key": o["Key"]} for o in page.get("Contents", [])]
            if keys:
                s3.delete_objects(Bucket=bucket, Delete={"Objects": keys})
                gone += len(keys)
        print(f"stored files in {bucket}: {gone} deleted")

    # Long tasks would look for rows that are gone. The judgment indexing does not run in Temporal.
    done = subprocess.run(
        [
            "docker",
            "exec",
            "legalai-temporal-1",
            "temporal",
            "workflow",
            "terminate",
            "--address",
            "127.0.0.1:7233",
            "--query",
            "ExecutionStatus='Running'",
            "--reason",
            "firm data reset",
            "--yes",
        ],
        check=False,
        capture_output=True,
        text=True,
    )
    print("open long tasks:", "ended" if done.returncode == 0 else "none to end")
    print("Done. Start the app with make dev; it makes the tables again and adds the sample firms.")


main()
