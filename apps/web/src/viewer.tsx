import { core, type DocumentHit, type Project, read } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { findCited } from "./marks";
import type { Pdf, Sheet } from "./pdf";
import { Page } from "./shell";
import { projectQuery } from "./thread";
import { Button, Problem, Waiting } from "./ui";

/** A file and page, or a cited passage, which knows its own file and page. */
export type Place = { document?: string; page?: number; passage?: string };
export function placeFrom(s: Record<string, unknown>): Place {
  const text = (v: unknown) => (typeof v === "string" && v ? v : undefined),
    n = Number(s.page);
  return { document: text(s.document), passage: text(s.passage), page: Number.isInteger(n) && n > 0 ? n : undefined };
}

export function FilePage() {
  const projectId = useParams({ strict: false }).projectId ?? "";
  const place = useSearch({ strict: false }) as Place;
  const go = useNavigate();
  const project = useQuery(projectQuery(projectId));
  if (project.error)
    return (
      <Page>
        <Problem error={project.error} />
      </Page>
    );
  if (!project.data)
    return (
      <Page>
        <Waiting>Opening the file…</Waiting>
      </Page>
    );
  return (
    <FileView
      key={place.document ?? place.passage}
      project={project.data}
      place={place}
      onPage={(page) =>
        void go({ to: "/projects/$projectId/file", params: { projectId }, search: { ...place, page }, replace: true })
      }
    />
  );
}

type Opened = { name: string } & ({ kind: "pdf"; pdf: Pdf } | { kind: "text"; text: string });

/** The link lasts a minute, so it is used at once, without our cookies, and forgotten. */
async function open(projectId: string, documentId: string, signal: AbortSignal): Promise<Opened> {
  const link = await read(
    core.POST("/v1/projects/{projectId}/documents/{documentId}/link", {
      params: { path: { projectId, documentId } },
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
  const { openPdf } = await import("./pdf"); // large, so it loads only when a file is opened
  return { name: link.name, kind: "pdf", pdf: await openPdf(new Uint8Array(await got.arrayBuffer())) };
}

function useFile(projectId: string, documentId: string | undefined) {
  const [file, setFile] = useState<Opened>();
  const [error, setError] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!documentId) return;
    const stop = new AbortController();
    let mine: Opened | undefined;
    const close = () => {
      if (mine?.kind === "pdf") mine.pdf.close();
    };
    setFile(undefined);
    setError(undefined);
    open(projectId, documentId, stop.signal).then(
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
  }, [projectId, documentId, attempt]);
  return { file, error, again: () => setAttempt((n) => n + 1) };
}

const zooms = [0.75, 1, 1.25, 1.5, 2, 3];

export function FileView({
  project,
  place,
  onPage,
}: {
  project: Project;
  place: Place;
  onPage: (page: number) => void;
}) {
  const projectId = project.id;
  const cited = useQuery<DocumentHit>({
    queryKey: ["place", projectId, place.passage],
    enabled: !!place.passage,
    staleTime: Infinity,
    queryFn: () =>
      read(
        core.GET("/v1/projects/{projectId}/passages/{passageId}", {
          params: { path: { projectId, passageId: place.passage! } },
        }),
      ),
  });
  const { file, error, again } = useFile(projectId, place.document ?? cited.data?.documentId);
  const [zoom, setZoom] = useState(1);
  const pages = file?.kind === "pdf" ? file.pdf.pages : 1;
  const page = Math.min(place.page ?? cited.data?.page ?? 1, pages);
  const words = file?.kind === "text" || cited.data?.page === page ? cited.data?.text : undefined; // a Word file has no pages
  const step = zooms.indexOf(zoom);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-line px-5 py-3 md:px-8">
        <p className="m-0 min-w-0 truncate">
          <Link
            to="/projects/$projectId/documents"
            params={{ projectId }}
            className="text-soft no-underline hover:underline"
          >
            {project.name} / Documents
          </Link>{" "}
          <span aria-hidden="true" className="text-soft">
            /
          </span>{" "}
          <span className="font-semibold">{file?.name ?? cited.data?.name ?? "File"}</span>
        </p>
        {file?.kind === "pdf" && (
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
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
        {cited.error && <Problem error={cited.error} retry={() => void cited.refetch()} />}
        {error ? <Problem error={error} retry={again} /> : null}
        {!file && !error && !cited.error && <Waiting>Opening the file…</Waiting>}
        {file?.kind === "pdf" && <PdfSheet pdf={file.pdf} page={page} zoom={zoom} cited={words} />}
        {file?.kind === "text" && <WordText text={file.text} cited={words} />}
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
      {error ? <Problem error={error} retry={() => setAttempt((n) => n + 1)} /> : null}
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
        <p className="mt-0 mb-4 text-[13px] text-soft">This is the text of the Word file, without its layout.</p>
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
