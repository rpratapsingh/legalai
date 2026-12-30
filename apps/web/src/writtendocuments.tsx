import {
  agents,
  ApiError,
  type DraftSource,
  type Matter,
  read,
  type Source,
  type WrittenBlock,
  type WrittenDocument,
  type WrittenDocumentSummary,
  type WrittenRun,
  type WrittenVersion,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useBlocker } from "@tanstack/react-router";
import { lazy, type ReactNode, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { canEdit } from "./data";
import type { EditorHandle } from "./editor";
import { ExportButtons } from "./export";
import { day } from "./format";
import { SourcePanel } from "./thread";
import { Button, ErrorNote, Label, type Look, Waiting, X } from "./ui";
import { isOpen, type Standing } from "./words";

const DocumentEditor = lazy(() => import("./editor")); // only who opens a document loads it

const moment = new Intl.DateTimeFormat("en-IN", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Kolkata" });

export const useWrittenDocuments = (matterId: string) =>
  useQuery<WrittenDocumentSummary[]>({
    queryKey: ["written-documents", matterId],
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/written-documents", { params: { path: { matterId } } })))
        .documents,
  });

const readDocument = (documentId: string, version?: number) =>
  read<WrittenDocument>(
    agents.GET("/v1/written-documents/{documentId}", { params: { path: { documentId }, query: { version } } }),
  );

const useDocument = (documentId: string) =>
  useQuery<WrittenDocument>({ queryKey: ["written-document", documentId], queryFn: () => readDocument(documentId) });

const useVersion = (documentId: string, version: number) =>
  useQuery<WrittenDocument>({
    queryKey: ["written-document", documentId, version],
    queryFn: () => readDocument(documentId, version),
  });

function Marks({ of: d, open = d.open }: { of: WrittenDocumentSummary; open?: number }) {
  return (
    <span className="flex flex-wrap items-center gap-1.5">
      {!d.added && <Label>For you only</Label>}
      {d.ready ? (
        <Label look="ok">Ready</Label>
      ) : open > 0 ? (
        <Label look="warn">{open} to settle</Label>
      ) : (
        <Label look="open">Nothing open</Label>
      )}
    </span>
  );
}

/** Stands in the thread, which everyone on the matter reads. Only who may open the
 *  document sees its name. */
export function DocumentCard({ documentId, onOpen }: { documentId: string; onOpen: (id: string) => void }) {
  const doc = useDocument(documentId);
  if (doc.isPending) return <Waiting>Opening the document…</Waiting>;
  if (doc.error instanceof ApiError && doc.error.status === 404)
    return (
      <p className="my-3 rounded border border-line p-3 text-[13px] text-soft">
        A document was written here. Only the person who asked for it can open it, until they add it to the matter.
      </p>
    );
  if (doc.error) return <ErrorNote error={doc.error} retry={() => void doc.refetch()} />;
  const d = doc.data.summary;
  return (
    <section
      aria-label="Document"
      className="my-3 flex flex-wrap items-center justify-between gap-3 rounded border border-line p-3"
    >
      <div className="min-w-0">
        <p className="m-0 mb-1 font-medium wrap-anywhere">{d.title}</p>
        <Marks of={d} />
      </div>
      <Button onClick={() => onOpen(documentId)}>Open</Button>
    </section>
  );
}

/** The folder "Made by legalAI" under Files. */
export function MadeByUs({ matterId, all }: { matterId: string; all: WrittenDocumentSummary[] }) {
  return (
    <ul className="m-0 list-none p-0">
      {all.map((d) => (
        <li
          key={d.id}
          className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-line py-2.5"
        >
          <span className="min-w-0">
            <Link
              to="/matters/$matterId/written-documents/$documentId"
              params={{ matterId, documentId: d.id }}
              className="text-ink no-underline hover:underline"
            >
              {d.title}
            </Link>
            <span className="ml-2.5 text-sm text-soft">{day(d.madeAt)}</span>
          </span>
          <Marks of={d} />
        </li>
      ))}
    </ul>
  );
}

const looks: Record<WrittenBlock["state"], { text: string; look: Look }> = {
  sourced: { text: "Sourced", look: "ok" },
  check: { text: "Check this", look: "warn" },
  lawyer: { text: "Your own words", look: "plain" },
};
const asSource = ({ quote: _, ...s }: DraftSource): Source => s;
const place = (s: DraftSource) =>
  s.kind === "file" ? `, page ${s.page}` : s.paragraph > 0 ? `, para ${s.paragraph}` : "";

/** What the paragraph with the caret rests on. */
function Under({
  of: s,
  onSource,
  onRight,
}: {
  of: Standing;
  onSource: (s: DraftSource) => void;
  onRight?: () => void;
}) {
  const state = s.confirmed ? { text: "Confirmed by a lawyer", look: "ok" as Look } : looks[s.state];
  return (
    <div
      role="group"
      aria-label="This paragraph"
      className="sticky -bottom-3 mt-4 -mb-3 flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t border-line bg-page pt-2.5 pb-4 text-[13px]"
    >
      <span className="text-soft">This paragraph:</span>
      <Label look={state.look}>{state.text}</Label>
      {s.sources.map((x, i) => (
        <button
          key={i}
          type="button"
          onClick={() => onSource(x)}
          className="cursor-pointer border-0 bg-transparent p-0 text-left text-link hover:underline"
        >
          {x.title}
          {place(x)}
        </button>
      ))}
      {isOpen(s) && <span className="text-warn">{s.note}</span>}
      {isOpen(s) && onRight && !s.note.startsWith("Fill in") && (
        <Button quiet onClick={onRight}>
          That's right
        </Button>
      )}
    </div>
  );
}

const styled = (r: WrittenRun, i: number) => {
  let out: ReactNode = r.text;
  if (r.underline) out = <u>{out}</u>;
  if (r.italic) out = <i>{out}</i>;
  if (r.bold) out = <b>{out}</b>;
  return <span key={i}>{out}</span>;
};

/** The words without the editor, for who cannot change them and for an earlier version. */
function Words({ blocks, onSource }: { blocks: WrittenBlock[]; onSource: (s: DraftSource) => void }) {
  return (
    <div className="doc">
      {blocks.map((b) => {
        const words = b.runs.map(styled);
        const as = isOpen(b) ? "doc-check" : b.state === "sourced" ? "doc-sourced" : undefined;
        const Heading = (["h1", "h2", "h3"] as const)[b.level - 1] ?? "h1";
        return (
          <div key={b.id}>
            {b.kind === "heading" ? (
              <Heading className={as}>{words}</Heading>
            ) : b.kind === "paragraph" ? (
              <p className={as}>{words}</p>
            ) : (
              <p className={as} data-list={b.kind} data-level={b.level}>
                {words}
              </p>
            )}
            {(b.sources.length > 0 || isOpen(b)) && (
              <span className="doc-from">
                {isOpen(b) && <span className="text-warn">Check this. {b.note} </span>}
                {b.sources.map((x, i) => (
                  <button
                    key={i}
                    type="button"
                    onClick={() => onSource(x)}
                    className="mr-2 cursor-pointer border-0 bg-transparent p-0 text-link hover:underline"
                  >
                    {x.title}
                    {place(x)}
                  </button>
                ))}
              </span>
            )}
          </div>
        );
      })}
    </div>
  );
}

const pages = {
  panel:
    "flex w-[min(56vw,860px)] shrink-0 flex-col border-l border-line bg-page max-xl:fixed max-xl:inset-0 max-xl:z-20 max-xl:w-full",
  page: "flex min-w-0 flex-1 flex-col",
};

/** One document, beside its thread or on a page of its own. */
export function WrittenDocumentView(p: {
  matter: Matter;
  documentId: string;
  as: keyof typeof pages;
  /** Another document that waits to be opened in its place. */
  next?: string;
  onStay?: () => void;
  /** It has something to ask, so nothing may lie over it. */
  onAsks?: () => void;
  onClose?: () => void;
}) {
  const { next, onClose } = p;
  const doc = useDocument(p.documentId);
  const first = useVersion(p.documentId, 1);
  // Writing begins from what the server holds now, never from an older copy kept here.
  const fresh = doc.data && first.data && doc.isFetchedAfterMount;
  const began = useRef(false);
  const lost = doc.error instanceof ApiError && doc.error.status === 404;
  const shows = !lost && !!fresh && (began.current || !doc.error);
  useEffect(() => {
    if (shows) began.current = true;
    else if (next) onClose?.();
  }, [shows, next, onClose]);
  if (shows && doc.data && first.data) return <Opened {...p} doc={doc.data} first={first.data.blocks} />;
  const error = doc.error ?? first.error;
  return (
    <aside aria-label="Document" className={`${pages[p.as]} p-6`}>
      {error ? (
        <ErrorNote error={error} retry={() => void Promise.all([doc.refetch(), first.refetch()])} />
      ) : (
        <Waiting>Opening the document…</Waiting>
      )}
      {p.onClose && (
        <Button quiet className="self-start" onClick={p.onClose}>
          Close
        </Button>
      )}
    </aside>
  );
}

function Opened({
  matter,
  doc,
  first,
  as,
  next,
  onStay,
  onAsks,
  onClose,
}: Parameters<typeof WrittenDocumentView>[0] & { doc: WrittenDocument; first: WrittenBlock[] }) {
  const cache = useQueryClient();
  const d = doc.summary;
  const documentId = d.id;
  const params = { path: { documentId } };
  const edit = canEdit(matter);
  const editor = useRef<EditorHandle>(null);
  const [start, setStart] = useState({ blocks: doc.blocks, run: 0 }); // another run is another editor
  const [based, setBased] = useState(doc.version);
  const [title, setTitle] = useState(d.title);
  const [dirty, setDirty] = useState(false);
  const [open, setOpen] = useState(d.open);
  const [source, setSource] = useState<DraftSource>();
  const [past, setPast] = useState(false);
  const [old, setOld] = useState<number>();
  const [closing, setClosing] = useState(false);
  const [adding, setAdding] = useState(false);
  const attempt = useRef<{ key: string; id: string }>(undefined);

  const leaving = useBlocker({ shouldBlockFn: () => dirty, enableBeforeUnload: () => dirty, withResolver: true });
  const asks = dirty && (leaving.status === "blocked" || closing || !!next);
  const stay = () => {
    leaving.reset?.();
    setClosing(false);
    onStay?.();
  };
  const go = () => {
    if (leaving.status === "blocked") leaving.proceed();
    else onClose?.();
  };
  useEffect(() => {
    if (next && !dirty) onClose?.();
  }, [next, dirty, onClose]);
  useEffect(() => {
    if (!asks) return;
    setSource(undefined);
    onAsks?.();
  }, [asks, onAsks]);

  /** Goes on from another version than the one on the screen. */
  const restart = useCallback((now: WrittenDocument) => {
    setStart((s) => ({ blocks: now.blocks, run: s.run + 1 }));
    setBased(now.version);
    setTitle(now.summary.title);
    setOpen(now.summary.open);
    setDirty(false);
  }, []);
  /** Tells the rest of the page. A version that is no longer the last is fetched again. */
  const share = (now: WrittenDocument) => {
    if (now.version === now.latest) cache.setQueryData(["written-document", documentId], now);
    else void cache.invalidateQueries({ queryKey: ["written-document", documentId], exact: true });
    void cache.invalidateQueries({ queryKey: ["written-versions", documentId] });
    void cache.invalidateQueries({ queryKey: ["written-documents", matter.id] });
  };
  /** Saves, and reads back the version this very save made, whatever came after it. */
  const send = async (body: object) => {
    const key = JSON.stringify([based, body]);
    if (attempt.current?.key !== key) attempt.current = { key, id: crypto.randomUUID() }; // a retry saves once
    const { id } = attempt.current;
    await read(
      agents.POST("/v1/written-documents/{documentId}/versions", { params, body: { basedOn: based, ...body, id } }),
    );
    attempt.current = undefined;
    setBased(based + 1);
    return readDocument(documentId, based + 1);
  };
  const save = useMutation({
    mutationFn: async () => {
      const now = await send({ title: title.trim(), blocks: editor.current?.blocks() ?? [] });
      editor.current?.adopt(first, now.blocks);
      setTitle((t) => t.trim());
      setDirty(false);
      share(now);
    },
    onSuccess: () => {
      setClosing(false);
      if (leaving.status === "blocked") leaving.reset();
    },
    onSettled: () => editor.current?.free(),
  });
  const back = useMutation({
    mutationFn: async (version: number) => {
      const now = await send({ bringBack: version });
      restart(now);
      share(now);
    },
    onSuccess: () => {
      setOld(undefined);
      setPast(false);
    },
  });
  const ready = useMutation({
    mutationFn: async (on: boolean) => {
      await read(
        agents.PUT("/v1/written-documents/{documentId}/ready", { params, body: { ready: on, version: based } }),
      );
      share(await readDocument(documentId, based));
    },
  });
  const newest = useMutation({
    mutationFn: async () => {
      const now = await readDocument(documentId);
      restart(now);
      share(now);
    },
    onSuccess: () => {
      for (const m of [save, back, ready]) m.reset();
    },
  });
  const add = useMutation({
    mutationFn: async () => {
      await read(agents.POST("/v1/written-documents/{documentId}/add", { params }));
      const now = await readDocument(documentId);
      cache.setQueryData(["written-document", documentId], now);
      void cache.invalidateQueries({ queryKey: ["written-documents", matter.id] });
    },
    onSuccess: () => setAdding(false),
  });
  const saving = save.isPending || back.isPending || newest.isPending || ready.isPending;
  const newer = doc.version > based;
  const clash =
    (newer && dirty) || [save.error, back.error, ready.error].some((e) => e instanceof ApiError && e.status === 409);
  useEffect(() => {
    if (newer && !dirty && !saving) restart(doc); // nothing of theirs is at stake
  }, [newer, dirty, saving, doc, restart]);
  const error = clash ? add.error : (save.error ?? back.error ?? ready.error ?? add.error ?? newest.error);
  const left = edit ? open : d.open;

  return (
    <>
      <aside
        aria-label="Document"
        className={`${pages[as]} ${source ? (as === "panel" ? "hidden" : "max-lg:hidden") : ""}`}
      >
        <header
          className={
            as === "panel" ? "border-b border-line px-6 py-3" : "mx-auto w-full max-w-[960px] px-5 py-4 md:px-0"
          }
        >
          <div className="flex items-start gap-3">
            {edit ? (
              <input
                aria-label="Name of the document"
                value={title}
                maxLength={200}
                disabled={saving}
                onChange={(e) => {
                  setTitle(e.target.value);
                  setDirty(true);
                }}
                className="min-w-0 flex-1 rounded border border-transparent bg-transparent px-1.5 py-0.5 text-[15px] font-semibold text-ink hover:border-line focus:border-line"
              />
            ) : (
              <h2 className="m-0 min-w-0 flex-1 text-[15px] font-semibold wrap-anywhere">{d.title}</h2>
            )}
            {onClose && (
              <button
                type="button"
                aria-label="Close document"
                onClick={() => (dirty ? setClosing(true) : onClose())}
                className="cursor-pointer rounded border border-line bg-page p-1.5 text-soft hover:bg-side"
              >
                <X size={14} aria-hidden />
              </button>
            )}
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-2">
            {edit && (
              <Button disabled={!dirty || saving || !title.trim()} onClick={() => save.mutate()}>
                {save.isPending ? "Saving…" : dirty ? "Save" : "Saved"}
              </Button>
            )}
            {edit &&
              (d.ready ? (
                <Button quiet disabled={dirty || saving} onClick={() => ready.mutate(false)}>
                  Not ready after all
                </Button>
              ) : (
                <Button quiet disabled={dirty || saving || left > 0} onClick={() => ready.mutate(true)}>
                  Mark as ready
                </Button>
              ))}
            <ExportButtons
              only="word"
              label="Download"
              path={`/v1/written-documents/${documentId}/export`}
              query="sources=false"
              name={d.ready ? d.title : `${d.title} (not ready)`}
            />
            <ExportButtons
              only="word"
              label="Working copy"
              path={`/v1/written-documents/${documentId}/export`}
              query="sources=true"
              name={`${d.title} (working copy)`}
            />
            <Button quiet aria-expanded={past} onClick={() => setPast((x) => !x)}>
              Earlier versions
            </Button>
            {edit && d.mine && !d.added && !adding && (
              <Button quiet onClick={() => setAdding(true)}>
                Add to the matter
              </Button>
            )}
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-2 text-[13px] text-soft">
            <Marks of={dirty ? { ...d, ready: false } : d} open={left} />
            {dirty
              ? "Not saved yet. A download holds the last saved words."
              : d.added
                ? "In the matter, for everyone on it."
                : "Nobody else can open this, not even the matter's owner."}
          </div>
          {adding && (
            <div className="mt-2 rounded bg-side p-3 text-[13px]">
              <p className="m-0 mb-2">
                Everyone on the matter will be able to open it, with its earlier versions. This cannot be taken back.
              </p>
              <div className="flex gap-2">
                <Button disabled={add.isPending || dirty} onClick={() => add.mutate()}>
                  Add it
                </Button>
                <Button quiet onClick={() => setAdding(false)}>
                  Cancel
                </Button>
                {dirty && <span className="self-center text-soft">Save your changes first.</span>}
              </div>
            </div>
          )}
          {asks && (
            <div role="alert" className="mt-2 rounded bg-warn-bg p-3 text-[13px] text-warn">
              <p className="m-0 mb-2">Your changes are not saved.</p>
              <div className="flex gap-2">
                <Button onClick={stay}>Go on writing</Button>
                <Button quiet onClick={go}>
                  Leave without saving
                </Button>
              </div>
            </div>
          )}
          {clash && (
            <div role="alert" className="mt-2 rounded bg-warn-bg p-3 text-[13px] text-warn">
              <p className="m-0 mb-2">
                There is a newer version than the one you began from, so your changes cannot be saved over it. Copy what
                you want to keep, then open the newest version.
              </p>
              <Button quiet disabled={newest.isPending} onClick={() => newest.mutate()}>
                Open the newest version
              </Button>
            </div>
          )}
          {error && <ErrorNote error={error} />}
          {past && <Versions documentId={documentId} latest={doc.latest} shown={old} onShow={setOld} />}
        </header>
        <div className="flex-1 overflow-y-auto px-6 pb-3">
          <div className={`mx-auto ${as === "panel" ? "max-w-[760px]" : "max-w-[960px]"}`}>
            {old !== undefined && (
              <Earlier
                documentId={documentId}
                version={old}
                onSource={setSource}
                onClose={() => setOld(undefined)}
                onBack={edit ? () => back.mutate(old) : undefined}
                busy={saving || dirty}
                why={dirty ? "Save your changes first." : ""}
              />
            )}
            <div hidden={old !== undefined}>
              {edit ? (
                <Suspense fallback={<Waiting>Opening the editor…</Waiting>}>
                  {left > 0 && (
                    <div className="mt-3 flex flex-wrap items-center gap-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
                      <span>
                        {left === 1 ? "One place needs you" : `${left} places need you`} before this is ready.
                      </span>
                      <Button quiet onClick={() => editor.current?.toFirstMark()}>
                        Go to the first
                      </Button>
                    </div>
                  )}
                  <DocumentEditor
                    key={start.run}
                    handle={editor}
                    first={first}
                    blocks={start.blocks}
                    locked={saving}
                    onChange={() => setDirty(true)}
                    onOpen={setOpen}
                  >
                    {(at, confirm) => <Under of={at} onSource={setSource} onRight={confirm} />}
                  </DocumentEditor>
                </Suspense>
              ) : (
                <Words blocks={doc.blocks} onSource={setSource} />
              )}
            </div>
          </div>
        </div>
      </aside>
      {source && <SourcePanel matterId={matter.id} source={asSource(source)} onClose={() => setSource(undefined)} />}
    </>
  );
}

function Versions({
  documentId,
  latest,
  shown,
  onShow,
}: {
  documentId: string;
  latest: number;
  shown?: number;
  onShow: (version?: number) => void;
}) {
  const all = useQuery<WrittenVersion[]>({
    queryKey: ["written-versions", documentId],
    queryFn: async () =>
      (await read(agents.GET("/v1/written-documents/{documentId}/versions", { params: { path: { documentId } } })))
        .versions,
  });
  if (all.isPending) return <Waiting>Loading versions…</Waiting>;
  if (all.error) return <ErrorNote error={all.error} retry={() => void all.refetch()} />;
  return (
    <ul
      aria-label="Versions"
      className="mt-2 mb-0 max-h-48 list-none overflow-y-auto rounded border border-line p-0 text-[13px]"
    >
      {all.data.map((v) => (
        <li key={v.version} className="border-t border-line first:border-t-0">
          <button
            type="button"
            aria-pressed={shown === v.version || (shown === undefined && v.version === latest)}
            onClick={() => onShow(v.version === latest ? undefined : v.version)}
            className="flex w-full cursor-pointer justify-between gap-3 border-0 bg-transparent px-3 py-1.5 text-left text-ink hover:bg-side aria-pressed:bg-side"
          >
            <span>
              Version {v.version}
              {v.version === latest && " · in use"}
              {v.version === 1 && " · as legalAI wrote it"}
              {v.copyOf !== undefined && ` · version ${v.copyOf} brought back`}
            </span>
            <span className="text-soft">
              {v.mine ? "You" : "A colleague"} · {moment.format(new Date(v.madeAt))}
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}

function Earlier({
  documentId,
  version,
  onSource,
  onClose,
  onBack,
  busy,
  why,
}: {
  documentId: string;
  version: number;
  onSource: (s: DraftSource) => void;
  onClose: () => void;
  onBack?: () => void;
  busy: boolean;
  why: string;
}) {
  const was = useVersion(documentId, version);
  return (
    <>
      <div className="mt-3 flex flex-wrap items-center gap-2 rounded bg-side px-3 py-2 text-[13px]">
        <span className="mr-auto">This is version {version}, not the one in use.</span>
        {why && <span className="text-soft">{why}</span>}
        {onBack && (
          <Button disabled={busy || !was.data} onClick={onBack}>
            Bring this version back
          </Button>
        )}
        <Button quiet onClick={onClose}>
          Back to the newest
        </Button>
      </div>
      {was.isPending && <Waiting>Opening the version…</Waiting>}
      {was.error && <ErrorNote error={was.error} retry={() => void was.refetch()} />}
      {was.data && <Words blocks={was.data.blocks} onSource={onSource} />}
    </>
  );
}
