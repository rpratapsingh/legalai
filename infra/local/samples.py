"""Invented files for the local flow tests. No real matter, person or company."""
import io
import urllib.request
import zipfile

from docx import Document
from PIL import Image, ImageDraw, ImageFont


def typed_pdf(lines):
    body = "BT /F1 12 Tf 60 760 Td 16 TL " + " ".join(f"({line}) Tj T*" for line in lines) + " ET"
    parts = ["<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
             "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
             f"<< /Length {len(body)} >>\nstream\n{body}\nendstream", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"]
    out, places = b"%PDF-1.4\n", []
    for n, part in enumerate(parts, 1):
        places.append(len(out))
        out += f"{n} 0 obj\n{part}\nendobj\n".encode()
    table = len(out)
    out += f"xref\n0 {len(parts) + 1}\n0000000000 65535 f \n".encode() + b"".join(f"{p:010} 00000 n \n".encode() for p in places)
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


TYPED = ["Invented supply agreement between Example Textiles and Sample Looms.", "4. Payment falls due within forty five days of delivery.",
         "9. Either side may end this agreement on sixty days written notice.", "12. Disputes go to a sole arbitrator sitting in Jaipur."]
SCAN = ["Invented legal notice dated 14 March 2024.", "The cheque for four lakh fifty thousand rupees was returned unpaid.",
        "The bank gave the reason as insufficient funds.", "Pay the full amount within fifteen days of this notice."]
LETTER = ["Invented letter from Meera Example to the factory manager.", "The loom on line three stopped on 2 February and was never repaired."]
FILES = {"agreement.pdf": (typed_pdf(TYPED), "ready"), "notice scan.pdf": (scanned_pdf(SCAN), "ready"), "letter.docx": (word(LETTER), "ready"),
         "not really a.pdf": (b"MZ this is a program, not a document" * 20, "failed"), "bomb.docx": (bomb(), "failed"), "broken.pdf": (b"%PDF-1.7 nothing else here at all", "failed")}


def scan_of_many_pages(pages):
    """A long scan, so a test can interrupt the reading."""
    made = []
    for n in range(1, pages + 1):
        page = Image.new("L", (1654, 2339), 250)
        draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=38)
        for i in range(18):
            draw.text((140, 200 + i * 62), f"Invented ledger page {n}, line {i + 1}, goods sent to the mill.", fill=25, font=font)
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
