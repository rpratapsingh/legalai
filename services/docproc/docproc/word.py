"""Reads Word files. Word has no fixed pages, so the text is one page."""

import hashlib
import io
import unicodedata

from docproc.extract import FORMAT_VERSION, exact


def extract(data: bytes) -> dict:
    from docling.datamodel.base_models import DocumentStream, InputFormat
    from docling.document_converter import DocumentConverter

    converter = DocumentConverter(allowed_formats=[InputFormat.DOCX])
    result = converter.convert(DocumentStream(name="document.docx", stream=io.BytesIO(data)))
    text = unicodedata.normalize("NFC", result.document.export_to_text()).strip()
    warnings = [] if text else ["the file has no text"]
    page = {"number": 1, "method": "text_layer" if text else "unreadable", "text": text, "figures": exact(text)}
    return {
        "format_version": FORMAT_VERSION,
        "source_sha256": hashlib.sha256(data).hexdigest(),
        "pages": [page],
        "warnings": warnings,
        "doubts": [],
    }
