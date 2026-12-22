// The only file that knows pdf.js. A PDF is untrusted: its scripts, forms, links
// and attachments are never used, and the bytes are fetched by us, so nothing in
// a file can make the browser load anything.
import { getDocument, GlobalWorkerOptions, type PageViewport, type PDFPageProxy, TextLayer, Util } from "pdfjs-dist";
import worker from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import { findCited } from "./marks";

GlobalWorkerOptions.workerSrc = worker;

export type Sheet = { element: HTMLElement; hasText: boolean; marked: boolean };
export type Pdf = {
  pages: number;
  sheet: (page: number, width: number, cited: string | undefined, stop: AbortSignal) => Promise<Sheet>;
  close: () => void;
};
export type Piece = { str: string; width: number; height: number; transform: number[]; hasEOL: boolean };

export async function openPdf(data: Uint8Array): Promise<Pdf> {
  const base = `${import.meta.env.BASE_URL}pdfjs/`; // copied there by vite.config.ts
  const task = getDocument({
    data,
    enableXfa: false,
    disableWorkerRendering: true,
    wasmUrl: `${base}wasm/`,
    cMapUrl: `${base}cmaps/`,
    iccUrl: `${base}iccs/`,
    standardFontDataUrl: `${base}standard_fonts/`,
  });
  const doc = await task.promise;
  return {
    pages: doc.numPages,
    close: () => void task.destroy(),
    sheet: async (n, width, cited, stop) => draw(await doc.getPage(n), width, cited, stop),
  };
}

const box = (parent: HTMLElement, className: string) => {
  const e = document.createElement("div");
  e.className = className;
  parent.append(e);
  return e;
};

async function draw(page: PDFPageProxy, width: number, cited: string | undefined, stop: AbortSignal): Promise<Sheet> {
  const viewport = page.getViewport({ scale: width / page.getViewport({ scale: 1 }).width });
  const element = document.createElement("div");
  element.className = "pdf-sheet";
  element.style.width = `${viewport.width}px`;
  element.style.height = `${viewport.height}px`;
  element.style.setProperty("--total-scale-factor", String(viewport.scale));
  const canvas = document.createElement("canvas");
  // A page can claim any size, so the picture has a limit and is stretched beyond it.
  const sharp = Math.min(window.devicePixelRatio || 1, 5000 / Math.max(viewport.width, viewport.height));
  canvas.width = Math.floor(viewport.width * sharp);
  canvas.height = Math.floor(viewport.height * sharp);
  element.append(canvas);
  const painting = page.render({ canvas, viewport, transform: [sharp, 0, 0, sharp, 0, 0] });
  const cancel = () => painting.cancel();
  stop.addEventListener("abort", cancel);
  try {
    const [content] = await Promise.all([page.getTextContent(), painting.promise]);
    const pieces = content.items.filter((i) => "str" in i) as Piece[];
    const found = cited ? markBoxes(pieces, cited, viewport) : [];
    const marks = box(element, "pdf-marks");
    marks.setAttribute("aria-hidden", "true");
    for (const b of found)
      Object.assign(box(marks, "pdf-mark").style, {
        left: `${b.left}px`,
        top: `${b.top}px`,
        width: `${b.width}px`,
        height: `${b.height}px`,
      });
    await new TextLayer({ textContentSource: content, container: box(element, "pdf-words"), viewport }).render();
    return { element, hasText: pieces.some((p) => p.str.trim()), marked: found.length > 0 };
  } finally {
    stop.removeEventListener("abort", cancel);
  }
}

/** One box for each piece of text that holds cited words. Where only part of a
 *  piece is cited, its share of the width is an estimate. */
export function markBoxes(pieces: Piece[], cited: string, viewport: Pick<PageViewport, "transform">) {
  let text = "";
  const starts = pieces.map((p) => {
    const at = text.length;
    text += p.str + (p.hasEOL ? "\n" : "");
    return at;
  });
  const span = findCited(text, cited);
  if (!span) return [];
  return pieces.flatMap((p, i) => {
    const at = starts[i]!,
      from = Math.max(span[0] - at, 0),
      to = Math.min(span[1] - at, p.str.length);
    if (from >= to || !p.str.slice(from, to).trim() || p.width === 0) return [];
    const [a, b, c, d, x, y] = p.transform as [number, number, number, number, number, number];
    const along = Math.hypot(a, b) || 1,
      up = Math.hypot(c, d) || 1,
      size = p.height || up;
    const corners = [
      [from, -0.2],
      [to, -0.2],
      [from, 0.85],
      [to, 0.85],
    ].map(([n, h]) => {
      const across = (n! / p.str.length) * p.width,
        high = h! * size;
      const point: [number, number] = [
        x + (a / along) * across + (c / up) * high,
        y + (b / along) * across + (d / up) * high,
      ];
      Util.applyTransform(point, viewport.transform);
      return point;
    });
    const xs = corners.map((q) => q[0]),
      ys = corners.map((q) => q[1]),
      left = Math.min(...xs),
      top = Math.min(...ys);
    return [{ left, top, width: Math.max(...xs) - left, height: Math.max(...ys) - top }];
  });
}
