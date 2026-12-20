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
