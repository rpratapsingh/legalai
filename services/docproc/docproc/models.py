"""Fetches the two models that find tables, at the exact versions we measured.

Usage: python -m docproc.models <folder>
Run once when the image is built, or once on a computer for local work. The
worker itself never downloads anything.
"""

import sys
from pathlib import Path

from docproc import tables

# From huggingface.co/docling-project. The first is Apache-2.0, the second CDLA-Permissive-2.0.
WANTED = (
    (
        tables.LAYOUT,
        "docling-project/docling-layout-heron-onnx",
        "40bde044036bb181c130ddf6c51792187268748f",
        "model.onnx",
    ),
    (
        tables.CELLS.split("/")[0],
        "docling-project/docling-models",
        "fc0f2d45e2218ea24bce5045f58a389aed16dc23",
        "model_artifacts/tableformer/accurate/*",
    ),
)


def fetch(folder: Path) -> None:
    from huggingface_hub import snapshot_download

    for name, repo, version, files in WANTED:
        snapshot_download(repo, revision=version, allow_patterns=[files], local_dir=folder / name)


if __name__ == "__main__":
    fetch(Path(sys.argv[1]).resolve())
