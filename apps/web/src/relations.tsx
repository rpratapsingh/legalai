import {
  agents,
  type FileRelation,
  type FileRelationList,
  type Matter,
  type MatterFile,
  type RelationKind,
  read,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { canEdit, gone, useMatterFiles } from "./data";
import { Button, ErrorNote, Eyebrow, Label, Panel, Waiting } from "./ui";

/** How a relation reads from either end. The order is the order on screen. */
const kinds: Record<RelationKind, { to: string; from: string; says: string }> = {
  changes: { to: "Changes", from: "Changed by", says: "changes" },
  replies_to: { to: "Replies to", from: "Replied to by", says: "replies to" },
  attached_to: { to: "Attached to", from: "Attached to it", says: "is attached to" },
  made_under: { to: "Made under", from: "Made under it", says: "is made under" },
  proves: { to: "Proves", from: "Proved by", says: "proves" },
  decides: { to: "Decides", from: "Decided by", says: "decides" },
  mentions: { to: "Mentions", from: "Mentioned in", says: "mentions" },
};
const order = Object.keys(kinds) as RelationKind[];

const dated = new Intl.DateTimeFormat("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" });
const called = (f: MatterFile | undefined) => f?.title || f?.name || "A file";
const pair = (r: { fromFile: string; toFile: string }) => [r.fromFile, r.toFile].sort().join();
const counts = (r: FileRelation) => r.state !== "dismissed";
const toCheck = (r: FileRelation) => r.state === "unclear";

/** The panel stays open from file to file where it does not cover the page. */
const wide = () => window.matchMedia?.("(min-width: 1024px)").matches ?? true;

/** The relations of a matter, or of one of its files. On the Files tab it is asked
 *  again now and then, because a round that starts by itself finds them too. */
const useRelations = (matterId: string, fileId?: string, watch = false) =>
  useQuery<FileRelationList>({
    queryKey: ["relations", matterId, fileId ?? ""],
    queryFn: () =>
      read(agents.GET("/v1/matters/{matterId}/file-relations", { params: { path: { matterId }, query: { fileId } } })),
    refetchInterval: (q) =>
      gone(q.state.error) ? false : q.state.data?.run?.status === "working" ? 2000 : watch && 30_000,
  });

function useDecide(matterId: string) {
  const cache = useQueryClient();
  return useMutation({
    mutationFn: ({ id, state }: { id: string; state: "confirmed" | "dismissed" | "open" }) =>
      read(agents.PUT("/v1/file-relations/{itemId}", { params: { path: { itemId: id } }, body: { state } })),
    onSettled: () =>
      Promise.all(["relations", "papers"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] }))),
  });
}

/** One relation: what it joins, the words that say so, and what a lawyer can do. */
function Relation({
  r,
  matterId,
  files,
  edit,
  settled,
  children,
}: {
  r: FileRelation;
  matterId: string;
  files: Map<string, MatterFile>;
  edit: boolean;
  /** A lawyer has since joined these two files in another way. */
  settled?: boolean;
  children: ReactNode;
}) {
  const decide = useDecide(matterId);
  const between = `${called(files.get(r.fromFile))} and ${called(files.get(r.toFile))}`;
  const act = (name: string, state: "confirmed" | "dismissed" | "open") => (
    <Button quiet disabled={decide.isPending} onClick={() => decide.mutate({ id: r.id, state })}>
      {name}
      <span className="sr-only">: {between}</span>
    </Button>
  );
  return (
    <li className="border-t border-line py-3 text-[13px]">
      <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
        <p className="m-0 min-w-0 flex-1 font-medium wrap-anywhere">{children}</p>
        {r.state === "unclear" && <Label look="warn">Check this</Label>}
        {r.state === "exact" && <Label>Exact match</Label>}
        {r.state === "confirmed" && (
          <Label look="ok">{r.foundBy === "lawyer" ? "Added by a lawyer" : "Confirmed"}</Label>
        )}
      </div>
      {r.quote && (
        <p className="m-0 mt-1 wrap-anywhere text-soft">
          “{r.quote}”{" "}
          <Link
            to="/matters/$matterId/file"
            params={{ matterId }}
            search={{ passage: r.passageId, related: wide() || undefined }}
            className="text-ink"
          >
            {called(files.get(r.inFile ?? ""))}, page {r.page}
          </Link>
        </p>
      )}
      {edit && (
        <div className="mt-2 flex flex-wrap gap-2">
          {(r.state === "exact" || r.state === "unclear") && act("Confirm", "confirmed")}
          {(r.state === "exact" || r.state === "unclear" || (r.state === "confirmed" && r.foundBy === "lawyer")) &&
            act("Not related", "dismissed")}
          {r.state === "confirmed" && r.foundBy === "run" && act("Undo", "open")}
          {r.state === "dismissed" && !settled && act("Undo", r.foundBy === "run" ? "open" : "confirmed")}
        </div>
      )}
      {decide.error && <ErrorNote error={decide.error} />}
    </li>
  );
}

const FileLink = ({ matterId, file, id }: { matterId: string; file?: MatterFile; id: string }) => (
  <>
    <Link
      to="/matters/$matterId/file"
      params={{ matterId }}
      search={{ file: id, related: wide() || undefined }}
      className="text-ink"
    >
      {called(file)}
    </Link>
    {file?.docDate && <span className="font-normal text-soft"> {dated.format(new Date(file.docDate))}</span>}
  </>
);

/** What an e-mail says by itself: which files came attached to it. No AI is needed. */
export function attached(fileId: string, files: MatterFile[]): { kind: "to" | "from"; file: MatterFile }[] {
  const email = files.find((f) => f.id === files.find((x) => x.id === fileId)?.partOf && f.kind === "email");
  const isEmail = files.some((f) => f.id === fileId && f.kind === "email");
  return [
    ...(email ? [{ kind: "to" as const, file: email }] : []),
    ...(isEmail ? files.filter((f) => f.partOf === fileId).map((file) => ({ kind: "from" as const, file })) : []),
  ];
}

/** The button in the viewer that opens the panel, with how many there are. */
export function RelatedButton(p: { matterId: string; fileId: string; open: boolean; onClick: () => void }) {
  const list = useRelations(p.matterId, p.fileId);
  const files = useMatterFiles(p.matterId);
  const n = (list.data?.relations ?? []).filter(counts).length + attached(p.fileId, files.data ?? []).length;
  return (
    <Button quiet aria-expanded={p.open} onClick={p.onClick}>
      Related files{n > 0 && ` · ${n}`}
    </Button>
  );
}

/** The files that belong with this one, and why. */
export function RelatedFiles({ matter, fileId, onClose }: { matter: Matter; fileId: string; onClose: () => void }) {
  const edit = canEdit(matter);
  const list = useRelations(matter.id, fileId);
  const all = useMatterFiles(matter.id);
  const files = new Map((all.data ?? []).map((f) => [f.id, f]));
  const relations = list.data?.relations ?? [];
  const mail = attached(fileId, all.data ?? []);
  const confirmed = new Set(relations.filter((r) => r.state === "confirmed").map(pair));
  const dismissed = relations.filter((r) => !counts(r));
  const other = (r: FileRelation) => (r.fromFile === fileId ? r.toFile : r.fromFile);
  const row = (r: FileRelation, lead = "") => (
    <Relation key={r.id} r={r} matterId={matter.id} files={files} edit={edit} settled={confirmed.has(pair(r))}>
      {lead}
      <FileLink matterId={matter.id} id={other(r)} file={files.get(other(r))} />
    </Relation>
  );
  const groups = order.flatMap((kind) =>
    (["to", "from"] as const).map((end) => ({
      name: kinds[kind][end],
      rows: relations.filter((r) => counts(r) && r.kind === kind && (r.fromFile === fileId) === (end === "to")),
      mail: kind === "attached_to" ? mail.filter((m) => m.kind === end) : [],
    })),
  );
  const ready = list.isSuccess && all.isSuccess;
  return (
    <Panel
      label="Related files"
      onClose={onClose}
      title={<h2 className="m-0 text-[15px] leading-snug font-semibold">Related files</h2>}
      top={
        <p className="my-1 text-[13px] text-soft">
          Files of this matter that belong with this one, and the words that say so.
        </p>
      }
    >
      {(list.isPending || all.isPending) && <Waiting>Loading related files…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {all.error && <ErrorNote error={all.error} retry={() => void all.refetch()} />}
      {ready && groups.every((g) => g.rows.length + g.mail.length === 0) && (
        <p className="text-[13px] text-soft">
          {list.data.run?.status === "working"
            ? "legalAI is looking for files that belong together."
            : list.data.run
              ? "Nothing was found. That does not show that no file belongs with this one."
              : "Nobody has looked yet. Press Find related files on the Files tab."}
        </p>
      )}
      {ready &&
        groups.map(
          (g) =>
            g.rows.length + g.mail.length > 0 && (
              <section key={g.name} aria-label={g.name} className="mt-5">
                <Eyebrow as="h3">{g.name}</Eyebrow>
                <ul className="m-0 mt-2 list-none border-b border-line p-0">
                  {g.mail.map(({ file }) => (
                    <li key={file.id} className="border-t border-line py-3 text-[13px]">
                      <p className="m-0 font-medium wrap-anywhere">
                        {file.status === "ready" ? (
                          <FileLink matterId={matter.id} id={file.id} file={file} />
                        ) : (
                          called(file)
                        )}
                      </p>
                      <p className="m-0 mt-1 text-soft">
                        {g.name === kinds.attached_to.to
                          ? "It came with this e-mail."
                          : "It came with this file, an e-mail."}
                      </p>
                    </li>
                  ))}
                  {g.rows.map((r) => row(r))}
                </ul>
              </section>
            ),
        )}
      {ready && edit && (
        <AddRelation
          matterId={matter.id}
          fileId={fileId}
          files={(all.data ?? []).filter(
            (f) => f.id !== fileId && f.status === "ready" && !confirmed.has(pair({ fromFile: fileId, toFile: f.id })),
          )}
        />
      )}
      {ready && dismissed.length > 0 && (
        <details className="mt-6 text-[13px]">
          <summary className="cursor-pointer text-soft">Marked not related · {dismissed.length}</summary>
          <ul className="m-0 mt-2 list-none border-b border-line p-0">
            {dismissed.map((r) => row(r, `${kinds[r.kind][r.fromFile === fileId ? "to" : "from"]}: `))}
          </ul>
        </details>
      )}
    </Panel>
  );
}

function AddRelation({ matterId, fileId, files }: { matterId: string; fileId: string; files: MatterFile[] }) {
  const cache = useQueryClient();
  const [open, setOpen] = useState(false);
  const [how, setHow] = useState("to replies_to");
  const [other, setOther] = useState("");
  const add = useMutation({
    mutationFn: () => {
      const [end, kind] = how.split(" ") as ["to" | "from", RelationKind];
      const [fromFile, toFile] = end === "to" ? [fileId, other] : [other, fileId];
      return read(
        agents.POST("/v1/matters/{matterId}/file-relations", {
          params: { path: { matterId } },
          body: { id: crypto.randomUUID(), fromFile, toFile, kind },
        }),
      );
    },
    onSuccess: async () => {
      setOpen(false);
      setOther("");
      await Promise.all(["relations", "papers"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] })));
    },
  });
  const look = "mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink";
  if (files.length === 0) return null;
  if (!open)
    return (
      <Button quiet className="mt-5" onClick={() => setOpen(true)}>
        Add a related file
      </Button>
    );
  return (
    <form
      aria-label="Add a related file"
      className="mt-5 grid gap-3 rounded border border-line p-3 text-[13px]"
      onSubmit={(e) => {
        e.preventDefault();
        if (other) add.mutate();
      }}
    >
      <label>
        <span className="text-soft">How they belong together</span>
        <select value={how} onChange={(e) => setHow(e.target.value)} className={look}>
          <optgroup label="This file">
            {order.map((k) => (
              <option key={k} value={`to ${k}`}>
                This file {kinds[k].says} the other
              </option>
            ))}
          </optgroup>
          <optgroup label="The other file">
            {order.map((k) => (
              <option key={k} value={`from ${k}`}>
                The other {kinds[k].says} this file
              </option>
            ))}
          </optgroup>
        </select>
      </label>
      <label>
        <span className="text-soft">The other file</span>
        <select value={other} onChange={(e) => setOther(e.target.value)} className={look}>
          <option value="">Choose a file</option>
          {files.map((f) => (
            <option key={f.id} value={f.id}>
              {called(f)}
              {f.docDate ? `, ${dated.format(new Date(f.docDate))}` : ""}
            </option>
          ))}
        </select>
      </label>
      {add.error && <ErrorNote error={add.error} />}
      <div className="flex gap-2">
        <Button type="submit" disabled={!other || add.isPending}>
          Add
        </Button>
        <Button quiet onClick={() => setOpen(false)}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** On the Files tab: looks for what belongs together, and shows what to check. */
export function FindRelated({ matter, docs }: { matter: Matter; docs: MatterFile[] }) {
  const cache = useQueryClient();
  const edit = canEdit(matter);
  const list = useRelations(matter.id, undefined, true);
  const [open, setOpen] = useState(false);
  const settle = () => cache.invalidateQueries({ queryKey: ["relations", matter.id] });
  const find = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/relation-runs", {
          params: { path: { matterId: matter.id } },
          body: { id: crypto.randomUUID() },
        }),
      ),
    onSettled: settle,
  });
  const stop = useMutation({
    mutationFn: (runId: string) => read(agents.POST("/v1/relation-runs/{runId}/stop", { params: { path: { runId } } })),
    onSettled: settle,
  });
  const files = new Map(docs.map((f) => [f.id, f]));
  const run = list.data?.run,
    working = run?.status === "working";
  const found = (list.data?.relations ?? []).filter(counts);
  const check = found.filter(toCheck);
  if (list.error) return <ErrorNote error={list.error} retry={() => void list.refetch()} />;
  if (!list.data || (!edit && !run && found.length === 0)) return null;
  const state = working
    ? run.filesDone < run.files
      ? `Reading files: ${run.filesDone} of ${run.files} done`
      : "Looking for files that belong together…"
    : run?.status === "failed"
      ? run.problem || "The last search did not finish. Look again."
      : run?.status === "stopped"
        ? "The last search was stopped."
        : run?.problem || (run ? "" : "Nobody has looked for files that belong together yet.");
  return (
    <section aria-label="Related files" className="mb-4 rounded border border-line px-4 py-2.5 text-[13px]">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <p role="status" className="m-0 text-soft">
          {found.length > 0 && (
            <span className="text-ink">
              {found.length} {found.length === 1 ? "pair" : "pairs"} of related files
              {check.length > 0 && `, ${check.length} to check`}.{" "}
            </span>
          )}
          {state || (found.length === 0 && "No files that belong together were found.")}
          {run && run.notRead.length > 0 && (
            <span className="block text-warn">
              Could not be read: {run.notRead.map((id) => called(files.get(id))).join(", ")}.
            </span>
          )}
        </p>
        <div className="flex flex-wrap gap-2">
          {check.length > 0 && (
            <Button quiet aria-expanded={open} onClick={() => setOpen((o) => !o)}>
              {open ? "Hide" : "Check them"}
            </Button>
          )}
          {edit &&
            (working ? (
              <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate(run.id)}>
                Stop<span className="sr-only"> looking for related files</span>
              </Button>
            ) : (
              <Button quiet disabled={find.isPending} onClick={() => find.mutate()}>
                Find related files
              </Button>
            ))}
        </div>
      </div>
      {(find.error ?? stop.error) && <ErrorNote error={find.error ?? stop.error} />}
      {open && check.length > 0 && (
        <ul className="m-0 mt-3 list-none p-0">
          {check.map((r) => (
            <Relation key={r.id} r={r} matterId={matter.id} files={files} edit={edit}>
              <FileLink matterId={matter.id} id={r.fromFile} file={files.get(r.fromFile)} />{" "}
              <span className="font-normal text-soft">{kinds[r.kind].says}</span>{" "}
              <FileLink matterId={matter.id} id={r.toFile} file={files.get(r.toFile)} />
            </Relation>
          ))}
        </ul>
      )}
    </section>
  );
}
