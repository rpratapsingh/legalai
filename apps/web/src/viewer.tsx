import { core, type FileHit, type Matter, read } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { withCorrections } from "./differ";
import { findCited } from "./marks";
import { readingsQuery } from "./review";
import type { Pdf, Sheet } from "./pdf";
import { Page } from "./shell";
import { matterQuery } from "./thread";
import { Button, ErrorNote, Waiting } from "./ui";

/** A file and page, or a cited passage, which knows its own file and page. */
export type Place = { file?: string; page?: number; passage?: string };
export function placeFrom(s: Record<string, unknown>): Place {
  const text = (v: unknown) => (typeof v === "string" && v ? v : undefined),
    n = Number(s.page);
  return { file: text(s.file), passage: text(s.passage), page: Number.isInteger(n) && n > 0 ? n : undefined };
}

export function FilePage() {
  const matterId = useParams({ strict: false }).matterId ?? "";
  const place = useSearch({ strict: false }) as Place;
  const go = useNavigate();
  const matter = useQuery(matterQuery(matterId));
  if (matter.error)
    return (
      <Page>
        <ErrorNote error={matter.error} />
      </Page>
    );
  if (!matter.data)
    return (
      <Page>
        <Waiting>Opening the file…</Waiting>
      </Page>
    );
  return (
    <FileView
      key={place.file ?? place.passage}
      matter={matter.data}
      place={place}
      onPage={(page) =>
        void go({ to: "/matters/$matterId/file", params: { matterId }, search: { ...place, page }, replace: true })
      }
    />
  );
}

type Tab = { name: string; rows: string[][] };
type Opened = { name: string } & (
  | { kind: "pdf"; pdf: Pdf }
  | { kind: "text"; text: string }
  | { kind: "sheet"; sheets: Tab[] }
  | { kind: "image"; url: string }
);

/** The link lasts a minute, so it is used at once, without our cookies, and forgotten. */
async function open(matterId: string, fileId: string, signal: AbortSignal): Promise<Opened> {
  const link = await read(
    core.POST("/v1/matters/{matterId}/files/{fileId}/link", {
      params: { path: { matterId, fileId } },
      signal,
    }),
  );
  const got = await fetch(link.url, { credentials: "omit", referrerPolicy: "no-referrer", cache: "no-store", signal });
  if (!got.ok) throw new Error("the file could not be fetched");
  if (link.kind === "text")
    return {
      name: link.name,
      kind: "text",
      text: ((await got.json()) as { pages: { text: string }[] }).pages.map((p) => p.text).join("\n\n"),
    };
  if (link.kind === "sheet") {
    const pages = ((await got.json()) as { pages: { sheet?: string; rows?: string[][]; number: number }[] }).pages;
    return {
      name: link.name,
      kind: "sheet",
      sheets: pages.map((p) => ({ name: p.sheet ?? `Sheet ${p.number}`, rows: p.rows ?? [] })),
    };
  }
  if (link.kind === "image") return { name: link.name, kind: "image", url: URL.createObjectURL(await got.blob()) };
  const { openPdf } = await import("./pdf"); // large, so it loads only when a file is opened
  return { name: link.name, kind: "pdf", pdf: await openPdf(new Uint8Array(await got.arrayBuffer())) };
}

function useFile(matterId: string, fileId: string | undefined) {
  const [file, setFile] = useState<Opened>();
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!fileId) return;
    const stop = new AbortController();
    let mine: Opened | undefined;
    const close = () => {
      if (mine?.kind === "pdf") mine.pdf.close();
      if (mine?.kind === "image") URL.revokeObjectURL(mine.url);
    };
    setFile(undefined);
    setError(undefined);
    open(matterId, fileId, stop.signal).then(
      (f) => {
        mine = f;
        if (stop.signal.aborted) close();
        else setFile(f);
      },
      (e: unknown) => {
        if (!stop.signal.aborted) setError(e);
      },
    );
    return () => {
      stop.abort();
      close();
    };
  }, [matterId, fileId, attempt]);
  return { file, error, again: () => setAttempt((n) => n + 1) };
}

const zooms = [0.75, 1, 1.25, 1.5, 2, 3];

export function FileView({ matter, place, onPage }: { matter: Matter; place: Place; onPage: (page: number) => void }) {
  const matterId = matter.id;
  const cited = useQuery<FileHit>({
    queryKey: ["place", matterId, place.passage],
    enabled: !!place.passage,
    staleTime: Infinity,
    queryFn: () =>
      read(
        core.GET("/v1/matters/{matterId}/passages/{passageId}", {
          params: { path: { matterId, passageId: place.passage! } },
        }),
      ),
  });
  const { file, error, again } = useFile(matterId, place.file ?? cited.data?.fileId);
  const [zoom, setZoom] = useState(1);
  const [view, setView] = useState<"original" | "text" | "both">("original");
  const fileId = place.file ?? cited.data?.fileId;
  const transcript = useQuery<{ number: number; text: string; method: string }[]>({
    queryKey: ["transcript", matterId, fileId],
    enabled: !!fileId && view !== "original",
    staleTime: Infinity,
    queryFn: async () => {
      const link = await read(
        core.POST("/v1/matters/{matterId}/files/{fileId}/link", {
          params: { path: { matterId, fileId: fileId! }, query: { text: true } },
        }),
      );
      const got = await fetch(link.url, { credentials: "omit", referrerPolicy: "no-referrer", cache: "no-store" });
      if (!got.ok) throw new Error("the text could not be fetched");
      return ((await got.json()) as { pages: { number: number; text: string; method: string }[] }).pages;
    },
  });
  const readings = useQuery({ ...readingsQuery(matterId), enabled: view !== "original" });
  const pages = file?.kind === "pdf" ? file.pdf.pages : file?.kind === "sheet" ? Math.max(file.sheets.length, 1) : 1;
  const page = Math.min(place.page ?? cited.data?.page ?? 1, pages);
  const words = file?.kind === "text" || cited.data?.page === page ? cited.data?.text : undefined; // a Word file has no pages
  const step = zooms.indexOf(zoom);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-line px-5 py-3 md:px-8">
        <p className="m-0 min-w-0 truncate">
          <Link to="/matters/$matterId/files" params={{ matterId }} className="text-soft no-underline hover:underline">
            {matter.name} / Files
          </Link>{" "}
          <span aria-hidden="true" className="text-soft">
            /
          </span>{" "}
          <span className="font-semibold">{file?.name ?? cited.data?.name ?? "File"}</span>
        </p>
        {file?.kind === "sheet" && pages > 1 && (
          <nav aria-label="Sheets" className="flex flex-wrap items-center gap-2 text-[13px]">
            {file.sheets.map((sheet, i) => (
              <Button key={sheet.name + String(i)} quiet aria-current={page === i + 1} onClick={() => onPage(i + 1)}>
                {sheet.name}
              </Button>
            ))}
          </nav>
        )}
        {file?.kind === "pdf" && (
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            <div role="group" aria-label="Show" className="flex gap-1">
              {(
                [
                  ["original", "Original"],
                  ["text", "Transcription"],
                  ["both", "Side by side"],
                ] as const
              ).map(([v, label]) => (
                <Button key={v} quiet aria-pressed={view === v} onClick={() => setView(v)}>
                  {label}
                </Button>
              ))}
            </div>
            {pages > 1 && (
              <>
                <Button quiet disabled={page <= 1} onClick={() => onPage(page - 1)}>
                  Previous page
                </Button>
                <PageBox key={page} page={page} pages={pages} onPage={onPage} />
                <Button quiet disabled={page >= pages} onClick={() => onPage(page + 1)}>
                  Next page
                </Button>
              </>
            )}
            <Button quiet aria-label="Smaller" disabled={step <= 0} onClick={() => setZoom(zooms[step - 1]!)}>
              −
            </Button>
            <span className="w-10 text-center text-soft">{zoom * 100}%</span>
            <Button
              quiet
              aria-label="Larger"
              disabled={step >= zooms.length - 1}
              onClick={() => setZoom(zooms[step + 1]!)}
            >
              +
            </Button>
          </div>
        )}
      </header>
      <main className="min-h-0 flex-1 overflow-auto bg-side px-5 py-6 md:px-8">
        {cited.error && <ErrorNote error={cited.error} retry={() => void cited.refetch()} />}
        {error ? <ErrorNote error={error} retry={again} /> : null}
        {!file && !error && !cited.error && <Waiting>Opening the file…</Waiting>}
        {file?.kind === "pdf" && (
          <div className={view === "both" ? "grid gap-4 md:grid-cols-2" : undefined}>
            {view !== "text" && (
              <div className={view === "both" ? "min-w-0 overflow-auto" : undefined}>
                <PdfSheet pdf={file.pdf} page={page} zoom={zoom} cited={words} />
              </div>
            )}
            {view !== "original" && (
              <PageText
                page={transcript.data?.find((p) => p.number === page)}
                pending={transcript.isPending}
                error={transcript.error}
                cited={words}
                corrections={(readings.data?.readings ?? []).filter(
                  (r) => r.fileId === fileId && r.page === page && r.decision === "corrected",
                )}
              />
            )}
          </div>
        )}
        {file?.kind === "text" && <WordText text={file.text} cited={words} />}
        {file?.kind === "sheet" && <SheetView sheet={file.sheets[page - 1]} cited={words} />}
        {file?.kind === "image" && (
          <figure className="m-0 mx-auto max-w-[1100px]">
            <img
              src={file.url}
              alt={file.name}
              className="block h-auto max-w-full rounded border border-line bg-page"
            />
            {words && <Unmarked cited={words} why="The words read from this photo:" />}
          </figure>
        )}
      </main>
    </div>
  );
}

function PageBox({ page, pages, onPage }: { page: number; pages: number; onPage: (page: number) => void }) {
  const [text, setText] = useState(String(page));
  const go = (e: FormEvent) => {
    e.preventDefault();
    const n = Number(text);
    if (Number.isInteger(n) && n >= 1 && n <= pages) onPage(n);
    else setText(String(page));
  };
  return (
    <form onSubmit={go} className="text-soft">
      <label>
        Page{" "}
        <input
          inputMode="numeric"
          value={text}
          onChange={(e) => setText(e.target.value)}
          className="w-14 rounded border border-line bg-page px-2 py-1.5 text-center text-ink"
        />
      </label>{" "}
      of {pages}
    </form>
  );
}

/** Says so when the cited words cannot be shown on the page itself. */
const Unmarked = ({ why, cited }: { why: string; cited: string }) => (
  <div role="status" className="mx-auto mb-4 max-w-[820px] rounded border border-line bg-page px-4 py-3 text-[13px]">
    <p className="m-0 text-soft">{why}</p>
    <blockquote className="m-0 mt-1 max-h-32 overflow-y-auto border-l-2 border-act pl-3 wrap-anywhere">
      {cited}
    </blockquote>
  </div>
);

function PdfSheet({ pdf, page, zoom, cited }: { pdf: Pdf; page: number; zoom: number; cited?: string }) {
  const here = useRef<HTMLDivElement>(null);
  const [sheet, setSheet] = useState<Sheet>();
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const stop = new AbortController();
    setError(undefined);
    pdf.sheet(page, Math.min(here.current?.clientWidth || 820, 820) * zoom, cited, stop.signal).then(
      (s) => {
        if (stop.signal.aborted) return;
        here.current?.replaceChildren(s.element);
        setSheet(s);
        s.element.querySelector(".pdf-mark")?.scrollIntoView?.({ block: "center" });
      },
      (e: unknown) => {
        if (!stop.signal.aborted) setError(e);
      },
    );
    return () => stop.abort();
  }, [pdf, page, zoom, cited, attempt]);
  return (
    <>
      {error ? <ErrorNote error={error} retry={() => setAttempt((n) => n + 1)} /> : null}
      {!sheet && !error && <Waiting>Drawing the page…</Waiting>}
      {cited && sheet && !sheet.marked && (
        <Unmarked
          cited={cited}
          why={
            sheet.hasText
              ? "The cited words are on this page, but their exact place couldn't be marked. They read:"
              : "This page is a scan, so the cited words can't be marked on it. They read:"
          }
        />
      )}
      <div ref={here} role="region" aria-label={`Page ${page}`} />
    </>
  );
}

/** The text we read from one page: from its text layer, or by OCR from the scan. */
function PageText({
  page,
  pending,
  error,
  cited,
  corrections,
}: {
  corrections: { readAs: string; corrected: string }[];
  page?: { text: string; method: string };
  pending: boolean;
  error: unknown;
  cited?: string;
}) {
  if (error) return <ErrorNote error={error} />;
  if (pending) return <Waiting>Opening the text…</Waiting>;
  if (!page?.text) return <p className="m-0 text-soft">No text could be read from this page.</p>;
  const [text, corrected] = withCorrections(page.text, corrections);
  const span = cited ? findCited(text, cited) : undefined;
  return (
    <article className="rounded border border-line bg-page px-6 py-5 text-[14px] whitespace-pre-wrap wrap-anywhere">
      <p className="mt-0 mb-3 text-[12px] text-soft">
        {page.method === "ocr" ? "Read from the scan. Check figures against the page." : "From the file's own text."}
        {corrected > 0 && ` ${corrected === 1 ? "1 line was" : `${corrected} lines were`} corrected by a lawyer.`}
      </p>
      {span ? (
        <>
          {text.slice(0, span[0])}
          <mark className="bg-wait/35 text-ink">{text.slice(...span)}</mark>
          {text.slice(span[1])}
        </>
      ) : (
        text
      )}
    </article>
  );
}

/** One sheet of a workbook, as the cells were last saved. The cited row is marked. */
function SheetView({ sheet, cited }: { sheet?: Tab; cited?: string }) {
  const mark = useRef<HTMLTableRowElement>(null);
  const hit = cited ? sheet?.rows.findIndex((r) => r.some((c) => c && cited.includes(c))) : -1;
  useEffect(() => {
    mark.current?.scrollIntoView?.({ block: "center" });
  }, [sheet, cited]);
  if (!sheet || sheet.rows.length === 0) return <p className="m-0 text-soft">This sheet is empty.</p>;
  const width = Math.max(...sheet.rows.map((r) => r.length));
  return (
    <div className="mx-auto max-w-full overflow-auto rounded border border-line bg-page">
      <table className="border-collapse text-[13px]">
        <tbody>
          {sheet.rows.map((row, i) => (
            <tr key={i} ref={i === hit ? mark : undefined} className={i === hit ? "bg-wait/35" : undefined}>
              <th scope="row" className="border border-line px-2 py-1 text-right font-normal text-soft tabular-nums">
                {i + 1}
              </th>
              {Array.from({ length: width }, (_, j) => (
                <td key={j} className="border border-line px-2 py-1 align-top whitespace-pre-wrap">
                  {row[j] ?? ""}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** A Word file opens as plain text. It is only ever text, so nothing in it can load or run. */
function WordText({ text, cited }: { text: string; cited?: string }) {
  const mark = useRef<HTMLElement>(null);
  useEffect(() => {
    mark.current?.scrollIntoView?.({ block: "center" });
  }, [text, cited]);
  const span = cited ? findCited(text, cited) : undefined;
  return (
    <>
      {cited && !span && (
        <Unmarked cited={cited} why="The exact place of the cited words couldn't be marked. They read:" />
      )}
      <article className="mx-auto max-w-[820px] rounded border border-line bg-page px-6 py-6 whitespace-pre-wrap wrap-anywhere md:px-10">
        <p className="mt-0 mb-4 text-[13px] text-soft">This is the text we read from the file, without its layout.</p>
        {span ? (
          <>
            {text.slice(0, span[0])}
            <mark ref={mark} className="bg-wait/35 text-ink">
              {text.slice(...span)}
            </mark>
            {text.slice(span[1])}
          </>
        ) : (
          text
        )}
      </article>
    </>
  );
}
