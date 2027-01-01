# syntax=docker/dockerfile:1
# Opens untrusted files, so it runs without root, with a read-only disk and no
# network except its queue and file storage.
FROM python:3.12-slim-bookworm AS build
COPY --from=ghcr.io/astral-sh/uv:0.11 /uv /usr/local/bin/uv
ENV UV_LINK_MODE=copy UV_COMPILE_BYTECODE=1 UV_PYTHON_DOWNLOADS=never
WORKDIR /app
COPY services/docproc/pyproject.toml services/docproc/uv.lock ./
RUN --mount=type=cache,target=/root/.cache/uv uv sync --locked --no-dev --no-install-project
COPY services/docproc/docproc docproc
# Graphics card software adds 5 GB that this image can never use.
RUN test ! -e /app/.venv/lib/python3.12/site-packages/nvidia
# The reading models go into the image. Nothing is downloaded while running.
RUN /app/.venv/bin/python -c "from docproc import ocr; ocr.engine().load()"
ENV TABLE_MODELS=/app/models
RUN /app/.venv/bin/python -m docproc.models /app/models && /app/.venv/bin/python -c "from docproc import tables; tables.load()"

FROM python:3.12-slim-bookworm
WORKDIR /app
COPY --from=build /app /app
ENV PATH=/app/.venv/bin:$PATH PYTHONDONTWRITEBYTECODE=1 HF_HUB_OFFLINE=1 OCR_ENGINE=rapidocr TABLE_MODELS=/app/models HOME=/tmp
USER 65532:65532
ENTRYPOINT ["python", "-m", "docproc.worker"]
