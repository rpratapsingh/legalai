import { core, type MatterFile, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { Button, ErrorNote, Label, Waiting } from "./ui";

type DocType = MatterFile["docType"];

/** The folders legalAI sorts files into, from what each says. */
export const KINDS: { type: Exclude<DocType, "">; name: string }[] = [
  { type: "contract", name: "Contracts and agreements" },
  { type: "correspondence", name: "Correspondence" },
  { type: "evidence", name: "Evidence and exhibits" },
  { type: "court_order", name: "Court orders and judgments" },
  { type: "invoice", name: "Invoices and billing" },
  { type: "other", name: "Other papers" },
];
export const kindName = (t: DocType) => KINDS.find((k) => k.type === t)?.name ?? "Not sorted yet";

const day = new Intl.DateTimeFormat("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" });
const clock = new Intl.DateTimeFormat("en-IN", { timeStyle: "short", timeZone: "Asia/Kolkata" });

export type KindShelf = DocType | "all" | "made";

/** legalAI's folders: one for each kind of paper, with how many files are in it. */
export function KindShelves({
  docs,
  made,
  open,
  onOpen,
}: {
  docs: MatterFile[];
  /** How many documents legalAI wrote that this person may open. */
  made: number;
  open: KindShelf;
  onOpen: (t: KindShelf) => void;
}) {
  const read = docs.filter((d) => d.status === "ready");
  const kinds = [...KINDS.map((k) => ({ ...k, n: read.filter((d) => d.docType === k.type).length }))].filter(
    (k) => k.n > 0,
  );
  const unsorted = read.filter((d) => d.docType === "").length;
  const shelf = (t: KindShelf, name: string, n: number) => (
    <li key={t}>
      <button
        type="button"
        aria-current={open === t}
        onClick={() => onOpen(t)}
        className={`flex w-full justify-between gap-3 rounded px-2 py-1 text-left text-[13px] ${open === t ? "bg-side font-semibold" : ""}`}
      >
        <span>{name}</span>
        <span className="text-soft tabular-nums">{n}</span>
      </button>
    </li>
  );
  return (
    <nav aria-label="legalAI's folders" className="w-56 shrink-0 max-md:w-full">
      <ul className="m-0 list-none p-0">
        {shelf("all", "All files", docs.length)}
        {kinds.map((k) => shelf(k.type, k.name, k.n))}
        {unsorted > 0 && shelf("", "Not sorted yet", unsorted)}
        {made > 0 && shelf("made", "Made by legalAI", made)}
      </ul>
      <p className="mt-2 mb-0 text-[12px] text-soft">
        Sorted by what each paper says. Change one under Details, and it moves.
      </p>
    </nav>
  );
}

/** What reading drew from a file, and how its reading went. */
export function Details({ matterId, d, canEdit }: { matterId: string; d: MatterFile; canEdit: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <details className="w-full text-[13px]" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="cursor-pointer text-soft">Details</summary>
      {open && (
        <div className="mt-2 grid gap-3 rounded border border-line px-3 py-2.5">
          <About matterId={matterId} d={d} canEdit={canEdit} />
          <Progress matterId={matterId} fileId={d.id} />
        </div>
      )}
    </details>
  );
}

function About({ matterId, d, canEdit }: { matterId: string; d: MatterFile; canEdit: boolean }) {
  const [changing, setChanging] = useState(false);
  return (
    <section aria-label="About this file">
      <p className="m-0">
        <span className="text-soft">Kind:</span> {kindName(d.docType)}
        {d.docDate && (
          <>
            {" "}
            · <span className="text-soft">Dated</span> {day.format(new Date(d.docDate))}
          </>
        )}
      </p>
      {d.summary ? (
        <p className="mt-1.5 mb-0">
          {d.summary}{" "}
          {d.summarySources.map((s, i) => (
            <Link
              key={s.passageId + String(i)}
              to="/matters/$matterId/file"
              params={{ matterId }}
              search={{ passage: s.passageId }}
              className="text-[12px] text-soft"
              aria-label={`The words on page ${s.page}`}
            >
              <sup>p. {s.page}</sup>{" "}
            </Link>
          ))}
        </p>
      ) : (
        d.status === "ready" && <p className="mt-1.5 mb-0 text-soft">No summary was written for this file.</p>
      )}
      {d.figures === "partly" && (
        <p className="mt-1.5 mb-0">
          <Label look="warn">Figures partly checked</Label> Some figures read differently the second time. They wait for
          you under{" "}
          <Link to="/matters/$matterId/review" params={{ matterId }}>
            Review
          </Link>
          .
        </p>
      )}
      {d.figures === "checked" && (
        <p className="mt-1.5 mb-0 text-soft">Every figure was exact, read the same twice, or checked by a lawyer.</p>
      )}
      {canEdit && d.status === "ready" && !changing && (
        <Button quiet onClick={() => setChanging(true)}>
          Change the title or kind
        </Button>
      )}
      {changing && <ChangeAbout matterId={matterId} d={d} onDone={() => setChanging(false)} />}
    </section>
  );
}

function ChangeAbout({ matterId, d, onDone }: { matterId: string; d: MatterFile; onDone: () => void }) {
  const cache = useQueryClient();
  const [title, setTitle] = useState(d.title || d.name);
  const [kind, setKind] = useState<DocType>(d.docType);
  const save = useMutation({
    mutationFn: () =>
      read(
        core.PUT("/v1/matters/{matterId}/files/{fileId}/about", {
          params: { path: { matterId, fileId: d.id } },
          body: { title: title.trim(), docType: kind },
        }),
      ),
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: ["files", matterId] });
      onDone();
    },
  });
  const send = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <form onSubmit={send} className="mt-2 flex flex-wrap items-end gap-2">
      <label className="grid gap-1">
        <span className="text-soft">Title</span>
        <input
          value={title}
          maxLength={200}
          onChange={(e) => setTitle(e.target.value)}
          className="w-72 rounded border border-line bg-page px-2 py-1 text-ink"
        />
      </label>
      <label className="grid gap-1">
        <span className="text-soft">Kind</span>
        <select
          value={kind}
          onChange={(e) => setKind(e.target.value as DocType)}
          className="rounded border border-line bg-page px-2 py-1 text-ink"
        >
          <option value="">Not sorted</option>
          {KINDS.map((k) => (
            <option key={k.type} value={k.type}>
              {k.name}
            </option>
          ))}
        </select>
      </label>
      <Button type="submit" disabled={save.isPending}>
        Save
      </Button>
      <Button quiet onClick={onDone}>
        Cancel
      </Button>
      {save.error && <ErrorNote error={save.error} />}
    </form>
  );
}

const steps: Record<string, string> = {
  checking: "Received and checked for malware",
  reading: "Pages read",
  indexing: "Made searchable",
  described: "Title and summary added",
  ready: "Ready",
  needs_password: "Waits for its password",
  duplicate: "Found to be a copy",
  unpacked: "Opened, and its files added",
  failed: "Stopped",
};

/** When the file reached each step of its reading. */
function Progress({ matterId, fileId }: { matterId: string; fileId: string }) {
  const got = useQuery({
    queryKey: ["steps", matterId, fileId],
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/files/{fileId}/steps", { params: { path: { matterId, fileId } } })))
        .steps,
  });
  if (got.isPending) return <Waiting>Loading its reading…</Waiting>;
  if (got.error) return <ErrorNote error={got.error} retry={() => void got.refetch()} />;
  const first = got.data[0] ? new Date(got.data[0].at).getTime() : 0;
  return (
    <section aria-label="Reading progress">
      <h4 className="m-0 mb-1 text-[12px] font-semibold tracking-wide text-soft uppercase">Reading progress</h4>
      <ol className="m-0 list-none p-0">
        {got.data.map((s) => (
          <li key={s.step} className="flex justify-between gap-4 py-0.5">
            <span>✓ {steps[s.step] ?? s.step}</span>
            <span className="text-soft tabular-nums">
              {clock.format(new Date(s.at))}
              {first > 0 && ` · ${Math.max(0, Math.round((new Date(s.at).getTime() - first) / 100) / 10)} s`}
            </span>
          </li>
        ))}
      </ol>
    </section>
  );
}

/** What happened to the matter's files, newest first. */
export function WhatHappened({ matterId }: { matterId: string }) {
  const feed = useQuery({
    queryKey: ["reading", matterId],
    queryFn: () => read(core.GET("/v1/matters/{matterId}/reading", { params: { path: { matterId } } })),
    refetchInterval: (q) => (q.state.data?.reading ? 2000 : false),
  });
  return (
    <section aria-label="What happened" className="mb-6 rounded border border-line px-4 py-3">
      <h3 className="m-0 text-sm font-semibold">What happened</h3>
      {feed.isPending && <Waiting>Loading…</Waiting>}
      {feed.error && <ErrorNote error={feed.error} retry={() => void feed.refetch()} />}
      {feed.data && (
        <>
          <p role="status" className="mt-1 mb-2 text-[13px] text-soft">
            {feed.data.reading
              ? `${feed.data.reading} ${feed.data.reading === 1 ? "file is" : "files are"} still being read.`
              : "Every file has been read."}
          </p>
          <ol className="m-0 max-h-72 list-none overflow-auto p-0 text-[13px]">
            {feed.data.items.map((it) => (
              <li key={it.fileId + it.step} className="flex justify-between gap-4 border-t border-line py-1">
                <span className="min-w-0 truncate">
                  {steps[it.step] ?? it.step}: {it.title || it.name}
                </span>
                <span className="shrink-0 text-soft tabular-nums">{clock.format(new Date(it.at))}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}
