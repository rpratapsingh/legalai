"""Invented files for the local flow tests. No real matter, person or company."""

import base64
import io
import urllib.request
import zipfile

from docx import Document
from PIL import Image, ImageDraw, ImageFont


def typed_pdf(lines):
    body = "BT /F1 12 Tf 60 760 Td 16 TL " + " ".join(f"({line}) Tj T*" for line in lines) + " ET"
    parts = [
        "<< /Type /Catalog /Pages 2 0 R >>",
        "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
        f"<< /Length {len(body)} >>\nstream\n{body}\nendstream",
        "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    out, places = b"%PDF-1.4\n", []
    for n, part in enumerate(parts, 1):
        places.append(len(out))
        out += f"{n} 0 obj\n{part}\nendobj\n".encode()
    table = len(out)
    out += f"xref\n0 {len(parts) + 1}\n0000000000 65535 f \n".encode() + b"".join(
        f"{p:010} 00000 n \n".encode() for p in places
    )
    return out + f"trailer << /Size {len(parts) + 1} /Root 1 0 R >>\nstartxref\n{table}\n%%EOF".encode()


def scanned_pdf(lines):
    page = Image.new("L", (1654, 2339), 250)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=38)
    for n, line in enumerate(lines):
        draw.text((140, 200 + n * 62), line, fill=25, font=font)
    out = io.BytesIO()
    page.rotate(0.6, fillcolor=250).save(out, "PDF", resolution=200)
    return out.getvalue()


def word(lines):
    d, out = Document(), io.BytesIO()
    for line in lines:
        d.add_paragraph(line)
    d.save(out)
    return out.getvalue()


def bomb():
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("word/document.xml", b"0" * (64 << 20))
    return out.getvalue()


TYPED = [
    "Invented supply agreement between Example Textiles and Sample Looms.",
    "4. Payment falls due within forty five days of delivery.",
    "9. Either side may end this agreement on sixty days written notice.",
    "12. Disputes go to a sole arbitrator sitting in Jaipur.",
]
SCAN = [
    "Invented legal notice dated 14 March 2024.",
    "The cheque for four lakh fifty thousand rupees was returned unpaid.",
    "The bank gave the reason as insufficient funds.",
    "Pay the full amount within fifteen days of this notice.",
]
LETTER = [
    "Invented letter from Meera Example to the factory manager.",
    "The loom on line three stopped on 2 February and was never repaired.",
]
FILES = {
    "agreement.pdf": (typed_pdf(TYPED), "ready"),
    "notice scan.pdf": (scanned_pdf(SCAN), "ready"),
    "letter.docx": (word(LETTER), "ready"),
    "not really a.pdf": (b"MZ this is a program, not a document" * 20, "failed"),
    "bomb.docx": (bomb(), "failed"),
    "broken.pdf": (b"%PDF-1.7 nothing else here at all", "failed"),
}


# An invented lease, locked with AES 256. PASSWORD opens it.
PASSWORD = "invented-pass"
LOCKED = base64.b64decode(
    "JVBERi0xLjcKJeLjz9MKMSAwIG9iago8PC9QYWdlcyAyIDAgUi9UeXBlL0NhdGFsb2c+PgplbmRvYmoKMyAwIG9iago8PC9Db250ZW50cyA0IDAgUi9NZWRpYUJveFswIDAgNTk1IDg0Ml0vUGFyZW"
    "50IDIgMCBSL1Jlc291cmNlczw8L0ZvbnQ8PC9GMSA1IDAgUj4+Pj4vVHlwZS9QYWdlPj4KZW5kb2JqCjQgMCBvYmoKPDwvTGVuZ3RoIDI0MD4+CnN0cmVhbQpIbLA8nmc0j4AFeMXd+nOKmWrwwiFq"
    "PrXh8Kolf9jC+ysvGRdjbSheP+ZPc1giuCa9CWn4GKo7tPyztu2ufkCdeHXVMo2EkLqqW1dIXnfCl/AcGNsMYX1Mu6KjR1IkcLsP0SIQkFjLspWOkW8jB6/3mxOcohN+K2ny3+Yzwfoe+LJHRyjgRc"
    "vw60j2dhmodsl2ipzL5FqrTDrl+RgaDU7WqOyiP+amMSS92G/3oClC8QSOl4nAXRwYttwQyimrk64wNYIUjWhP38SUMSYT6F0R1gocUw3R233HEERaQnxzfPc3L/iPBEe3LQP9W8N0D40KZW5kc3Ry"
    "ZWFtCmVuZG9iago1IDAgb2JqCjw8L0Jhc2VGb250L0hlbHZldGljYS9TdWJ0eXBlL1R5cGUxL1R5cGUvRm9udD4+CmVuZG9iagoyIDAgb2JqCjw8L0NvdW50IDEvS2lkc1szIDAgUl0vVHlwZS9QYW"
    "dlcz4+CmVuZG9iago2IDAgb2JqCjw8L0NyZWF0aW9uRGF0ZSh302tT4skBf9ikC5Auyf+73ef5AW45rFbQ42TnteHu03Fgu0WrY9U8O1xilzss7JlkKS9Nb2REYXRlKK7+1QBKetgvhJKuLcyU38Nw"
    "BqraJon3TUrQ1Z5cKZmoB4G6tiwZrujkZHwUpFWOaTspL1Byb2R1Y2VyKN2z06P/0FcP/tmg9itj/FGci7FB1AQHG9+27O3AC+BSKT4+CmVuZG9iago3IDAgb2JqCjw8L0NGPDwvU3RkQ0Y8PC9BdX"
    "RoRXZlbnQvRG9jT3Blbi9DRk0vQUVTVjMvTGVuZ3RoIDMyPj4+Pi9GaWx0ZXIvU3RhbmRhcmQvTGVuZ3RoIDI1Ni9PPGJhMTg0YzkzYzZiYjQxY2RiMzUwZjg3MjZmNWIyNDM2ZmZkODlkZDVmZmRk"
    "ZGY0Yjc1OWZkMzgxODhiZTVlYWJlOTMxYTA3YzUwZDJkMzgxODg3ZjlhOTU0OTExZTA1ZD4vT0U8YzUyMzNlMmVjNTVhZGViYjg3YzljMDE2YzY4OGM5ODBhNmU0OTBkZjc5NDcyM2IxZmE2NjNlYz"
    "U4ZTYzNDA2MD4vUCAtMTg0OS9QZXJtczw2MjExZmRhMDMzMjhjYjZkMTJlZGNlYjExMDRhODIzMD4vUiA1L1N0bUYvU3RkQ0YvU3RyRi9TdGRDRi9VPGYzNjExMWI0MWVmYTZkN2ViMzYyYzZmYmJh"
    "YTIyM2I3Mjg4MDE5M2EzMDUzZDg5ZDUxMGUyYzJjMjk3MmE3ZjYyOTg5ZjhlMzhkZTQ2OWI5OTExMGJmMzdhZDZhZTdhMj4vVUU8ZTlkMDliOWVmOWNjMGRmNTliYTg1Mjc5OGFjYmIyNDg2MGRkYz"
    "JlZTE0MjI0Y2RkMGRiYTcxMDcxY2I0ODBhNT4vViA1Pj4KZW5kb2JqCnhyZWYKMCA4CjAwMDAwMDAwMDAgNjU1MzUgZiAKMDAwMDAwMDAxNSAwMDAwMCBuIAowMDAwMDAwNTI0IDAwMDAwIG4gCjAw"
    "MDAwMDAwNjAgMDAwMDAgbiAKMDAwMDAwMDE3MiAwMDAwMCBuIAowMDAwMDAwNDYxIDAwMDAwIG4gCjAwMDAwMDA1NzUgMDAwMDAgbiAKMDAwMDAwMDc2MSAwMDAwMCBuIAp0cmFpbGVyCjw8L0VuY3"
    "J5cHQgNyAwIFIvSURbPEE3MzA3OTBBNEUxNDYyQkQzQjFCNTdCNkUyMzU4QkQ5PiA8QTczMDc5MEE0RTE0NjJCRDNCMUI1N0I2RTIzNThCRDk+XS9JbmZvIDYgMCBSL1Jvb3QgMSAwIFIvU2l6ZSA4"
    "Pj4Kc3RhcnR4cmVmCjEyNzkKJSVFT0YK"
)


def scan_of_many_pages(pages):
    """A long scan, so a test can interrupt the reading."""
    made = []
    for n in range(1, pages + 1):
        page = Image.new("L", (1654, 2339), 250)
        draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=38)
        for i in range(18):
            draw.text(
                (140, 200 + i * 62),
                f"Invented ledger page {n}, line {i + 1}, goods sent to the mill.",
                fill=25,
                font=font,
            )
        draw.text((140, 1500), f"Entry made on {n} June 2023.", fill=25, font=font)
        made.append(page)
    out = io.BytesIO()
    made[0].save(out, "PDF", resolution=200, save_all=True, append_images=made[1:])
    return out.getvalue()


def add(person, docs, name, data):
    """Uploads the way the browser does: ask, send to storage, confirm."""
    code, up = person.call("POST", docs, {"name": name, "bytes": len(data)})
    assert code == 201, (code, up)
    with urllib.request.urlopen(urllib.request.Request(up["uploadUrl"], data, method="PUT"), timeout=30) as r:
        assert r.status == 200
    assert person.call("POST", f"{docs}/{up['id']}/uploaded")[0] == 202
    return up["id"]


def long_pdf(pages):
    """A typed file with many pages. Each page is a list of lines."""
    safe = lambda line: line.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")
    n = len(pages)
    parts = [
        "<< /Type /Catalog /Pages 2 0 R >>",
        f"<< /Type /Pages /Kids [{' '.join(f'{4 + 2 * i} 0 R' for i in range(n))}] /Count {n} >>",
        "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    for i, lines in enumerate(pages):
        body = "BT /F1 11 Tf 60 790 Td 15 TL " + " ".join(f"({safe(line)}) Tj T*" for line in lines) + " ET"
        parts += [
            f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents {5 + 2 * i} 0 R /Resources << /Font << /F1 3 0 R >> >> >>",
            f"<< /Length {len(body)} >>\nstream\n{body}\nendstream",
        ]
    out, places = bytearray(b"%PDF-1.4\n"), []
    for k, part in enumerate(parts, 1):
        places.append(len(out))
        out += f"{k} 0 obj\n{part}\nendobj\n".encode()
    table = len(out)
    out += f"xref\n0 {len(parts) + 1}\n0000000000 65535 f \n".encode() + b"".join(
        f"{p:010} 00000 n \n".encode() for p in places
    )
    return bytes(out) + f"trailer << /Size {len(parts) + 1} /Root 1 0 R >>\nstartxref\n{table}\n%%EOF".encode()
