import { getDocument } from "pdfjs-dist/legacy/build/pdf.mjs";
import { expect, test } from "vitest";
import { findCited } from "./marks";
import { markBoxes, type Piece } from "./pdf";

const cut = (page: string, cited: string) => {
  const s = findCited(page, cited);
  return s && page.slice(...s);
};

test("spaces, line ends, hyphens and letter forms do not hide the words", () => {
  expect(cut("The ten-\nant  pays rent.", "tenant pays")).toBe("ten-\nant  pays");
  expect(cut("an eﬃcient “ofﬁce”", "efficient office")).toBe("eﬃcient “ofﬁce");
  expect(cut("किरायेदार साठ दिन की सूचना देगा।", "साठ दिन की सूचना")).toBe("साठ दिन की सूचना");
  expect(cut("Nothing like it here.", "sixty days")).toBeUndefined();
  expect(cut("Any page", " — ")).toBeUndefined();
});

test("words that stand on the page twice are not marked, because the wrong one would mislead", () => {
  expect(cut("Rent is due. Later: rent is due.", "rent is due")).toBeUndefined();
  expect(cut("Rent is due on the fifth.", "rent is due")).toBe("Rent is due");
});

test("one misread word does not lose a long passage, but a different one is never marked", () => {
  const said =
    "Either side may end this agreement on sixty days written notice, and the deposit is then returned within thirty days of the keys being handed over.";
  const misread = said.replace("deposit", "dep0sit");
  expect(cut(`Before. ${misread} After.`, said)).toBe(misread.slice(0, -1));
  expect(
    cut(`${said.slice(0, 60)} ${"Something else entirely is written here. ".repeat(20)} ${said.slice(-60)}`, said),
  ).toBeUndefined();
});

/** An invented page with two lines of text. */
function pdf(lines: string[]): Uint8Array {
  const body = `BT /F1 12 Tf 60 760 Td 16 TL ${lines.map((l) => `(${l}) Tj T*`).join(" ")} ET`;
  const parts = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
    `<< /Length ${body.length} >>\nstream\n${body}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  let out = "%PDF-1.4\n";
  const at = parts.map((p, i) => {
    const n = out.length;
    out += `${i + 1} 0 obj\n${p}\nendobj\n`;
    return n;
  });
  const table = out.length;
  out += `xref\n0 6\n0000000000 65535 f \n${at.map((n) => `${String(n).padStart(10, "0")} 00000 n \n`).join("")}trailer << /Size 6 /Root 1 0 R >>\nstartxref\n${table}\n%%EOF`;
  return new TextEncoder().encode(out);
}

test("marks land on the lines of a real PDF that hold the words", async () => {
  const task = getDocument({
    data: pdf(["Payment falls due within forty five days of", "delivery. Disputes go to an arbitrator."]),
  });
  const page = await (await task.promise).getPage(1);
  const pieces = (await page.getTextContent()).items as Piece[];
  const boxes = markBoxes(pieces, "forty five days of delivery", page.getViewport({ scale: 2 }));
  await task.destroy();
  expect(boxes).toHaveLength(2);
  const [first, second] = boxes as [(typeof boxes)[0], (typeof boxes)[0]];
  expect(first.left).toBeGreaterThan(120 + 100); // starts partway along the first line
  expect(second.left).toBeCloseTo(120, 0); // and at the beginning of the second
  for (const [b, baseline] of [
    [first, 80],
    [second, 112],
  ] as const) {
    expect(b.top).toBeLessThan(baseline);
    expect(b.top + b.height).toBeGreaterThan(baseline);
    expect(b.height).toBeLessThan(32);
  }
});
