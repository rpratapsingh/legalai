import asyncio

import pytest

from docproc import worker


def refuse(times: int, monkeypatch) -> list:
    tries = []

    async def connect(address):
        tries.append(address)
        if len(tries) <= times:
            raise RuntimeError("Failed client connect: Name or service not known")
        return "connected"

    monkeypatch.setattr(worker.Client, "connect", connect)
    return tries


def test_a_short_gap_at_startup_does_not_end_the_program(monkeypatch):
    tries = refuse(3, monkeypatch)
    assert asyncio.run(worker.connect("temporal:7233", pause=0.001)) == "connected"
    assert len(tries) == 4


def test_it_gives_up_in_the_end(monkeypatch):
    refuse(10**6, monkeypatch)
    with pytest.raises(RuntimeError, match="Name or service not known"):
        asyncio.run(worker.connect("temporal:7233", limit=0.02, pause=0.001))


def test_the_reference_comes_from_the_task_and_reaches_each_line(capsys):
    from temporalio.converter import PayloadConverter
    from temporalio.worker import ActivityInboundInterceptor, ExecuteActivityInput
    import json

    parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

    class Step(ActivityInboundInterceptor):
        def __init__(self):
            pass

        async def execute_activity(self, input):
            worker.log("INFO", "file read", outcome="ok")
            return "done"

    carry = worker.Carry().intercept_activity(Step())
    headers = {"legalai-trace": PayloadConverter.default.to_payload(parent)}
    assert (
        asyncio.run(carry.execute_activity(ExecuteActivityInput(fn=None, args=[], executor=None, headers=headers)))
        == "done"
    )
    line = json.loads(capsys.readouterr().out)
    assert line["trace"] == "4bf92f3577b34da6a3ce929d0e0e4736" and line["service"] == "docproc"
    worker.log("INFO", "after")
    assert "trace" not in json.loads(capsys.readouterr().out)


def test_a_bad_header_gives_no_reference():
    assert worker.reference("not a traceparent") == ""
    assert worker.reference("00-" + "0" * 32 + "-00f067aa0ba902b7-01") == ""
