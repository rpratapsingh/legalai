import { core, type Document, type DocumentHits, type Project, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type DragEvent, type FormEvent, useRef, useState } from "react";
import { FolderHead, Folders, inside, MoveBar, type Shelf, useFolders } from "./folders";
import { FilesInTrash, TrashFile } from "./deletions";
import { SaveFile } from "./export";
import { Unlock } from "./unlock";
import { Button, Label, Paperclip, Problem, Search, Waiting } from "./ui";

const LIMIT = 200 * 1024 * 1024;

/** Says what is wrong with a file before anything is sent. */
export function refuse(file: { name: string; size: number }): string | undefined {
  if (!/\.(pdf|docx)$/i.test(file.name)) return "Only PDF and Word (.docx) files can be read.";
  if (file.size === 0) return "This file is empty.";
  if (file.size > LIMIT) return "This file is larger than 200 MB.";
}

/** The file goes straight to storage with a link that works once, for this size. */
export async function upload(projectId: string, file: File, folderId?: string): Promise<void> {
  const params = { path: { projectId } };
  const made = await read(
    core.POST("/v1/projects/{projectId}/documents", {
      params,
      body: { name: file.name, bytes: file.size, ...(folderId ? { folderId } : {}) },
    }),
  );
  const sent = await fetch(made.uploadUrl, {
    method: "PUT",
    body: file,
    credentials: "omit",
    referrerPolicy: "no-referrer",
  });
  if (!sent.ok) throw new Error("the file could not be stored");
  await read(
    core.POST("/v1/projects/{projectId}/documents/{documentId}/uploaded", {
      params: { path: { projectId, documentId: made.id } },
    }),
  );
}

const busy: Partial<Record<Document["status"], string>> = {
  uploading: "Uploading…",
  checking: "Checking the file…",
  reading: "Reading pages…",
  indexing: "Making it searchable…",
};

export function Status({ d }: { d: Document }) {
  if (d.status === "failed") return <Label look="gap">{d.problem}</Label>;
  if (d.status === "needs_password") return <Label look="warn">Needs a password</Label>;
  if (d.status !== "ready") return <span className="text-sm text-soft">{busy[d.status]}</span>;
  if (d.warnings.length === 0) return <Label look="ok">Ready</Label>;
  return (
    <details className="text-sm">
      <summary className="cursor-pointer">
        <Label look="warn">
          Ready, check {d.warnings.length} {d.warnings.length === 1 ? "page" : "pages"}
        </Label>
      </summary>
      <ul className="mt-2 list-none p-0 text-soft">
        {d.warnings.map((w) => (
          <li key={w}>{w}</li>
        ))}
      </ul>
    </details>
  );
}

/** The Files button in a reply box. The files join the matter's documents. */
export function AttachFiles({ projectId }: { projectId: string }) {
  const cache = useQueryClient();
  const picker = useRef<HTMLInputElement>(null);
  const [left, setLeft] = useState(0);
  const [done, setDone] = useState(0);
  const [problems, setProblems] = useState<string[]>([]);
  const add = async (files: File[]) => {
    const good = files.filter((f) => !refuse(f));
    setProblems(files.flatMap((f) => (refuse(f) ? [`${f.name}: ${refuse(f)}`] : [])));
    setDone(0);
    setLeft(good.length);
    for (const f of good) {
      try {
        await upload(projectId, f);
        setDone((n) => n + 1);
      } catch {
        setProblems((p) => [...p, `${f.name}: The upload didn't finish. Add the file again.`]);
      }
      setLeft((n) => n - 1);
    }
    void cache.invalidateQueries({ queryKey: ["documents", projectId] });
  };
  return (
    <>
      <input
        ref={picker}
        type="file"
        multiple
        accept=".pdf,.docx"
        aria-label="Choose files"
        className="hidden"
        onChange={(e) => {
          void add([...(e.target.files ?? [])]);
          e.target.value = "";
        }}
      />
      <Button quiet disabled={left > 0} onClick={() => picker.current?.click()}>
        <Paperclip size={14} aria-hidden />
        Files
      </Button>
      {(left > 0 || done > 0 || problems.length > 0) && (
        <div role="status" className="order-last w-full text-[13px] text-soft">
          {left > 0
            ? `Uploading ${left} ${left === 1 ? "file" : "files"}…`
            : done > 0 &&
              `${done} ${done === 1 ? "file" : "files"} added to Documents. Answers can use ${done === 1 ? "it" : "them"} once ${done === 1 ? "it has" : "they have"} been read.`}
          {problems.map((p) => (
            <p key={p} className="m-0 text-warn">
              {p}
            </p>
          ))}
        </div>
      )}
    </>
  );
}

type Sending = { key: number; name: string; problem?: string };

export function Documents({ project }: { project: Project }) {
  const cache = useQueryClient();
  const key = ["documents", project.id];
  const list = useQuery<Document[]>({
    queryKey: key,
    queryFn: async () =>
      (await read(core.GET("/v1/projects/{projectId}/documents", { params: { path: { projectId: project.id } } })))
        .documents,
    // Ask again only while something is still being read.
    refetchInterval: (q) => (q.state.data?.some((d) => d.status in busy) ? 1500 : false),
  });
  const [sending, setSending] = useState<Sending[]>([]);
  const [over, setOver] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const next = useRef(0);
  const folders = useFolders(project.id);
  const [open, setOpen] = useState<Shelf>("all");
  const [chosen, setChosen] = useState<string[]>([]);
  const [words, setWords] = useState("");
  const look = useMutation<DocumentHits, Error, string>({
    mutationFn: (query) =>
      read(
        core.POST("/v1/projects/{projectId}/documents/search", {
          params: { path: { projectId: project.id } },
          body: { query },
        }),
      ),
  });
  const canAdd = project.role !== "viewer" && project.status === "active";

  const folder = folders.data?.find((f) => f.id === open);
  const add = async (files: File[]) => {
    const jobs = files.map((file) => ({ file, key: next.current++, problem: refuse(file) }));
    setSending((s) => [
      ...s.filter((x) => !x.problem),
      ...jobs.map(({ file, key, problem }) => ({ key, name: file.name, problem })),
    ]);
    const queue = jobs.filter((j) => !j.problem);
    const worker = async () => {
      for (let j = queue.shift(); j; j = queue.shift()) {
        const { key: k, file } = j;
        try {
          await upload(project.id, file, folder?.id);
          setSending((s) => s.filter((x) => x.key !== k));
        } catch {
          setSending((s) =>
            s.map((x) => (x.key === k ? { ...x, problem: "The upload didn't finish. Add the file again." } : x)),
          );
        }
        void cache.invalidateQueries({ queryKey: key });
      }
    };
    await Promise.all([worker(), worker(), worker()]); // three at a time
  };
  const drop = (e: DragEvent) => {
    e.preventDefault();
    setOver(false);
    if (canAdd) void add([...e.dataTransfer.files]);
  };
  const shelf: Shelf = open === "all" || (open === "none" && folders.data?.length) || folder ? open : "all"; // the open folder may have been deleted
  const docs = list.data ?? [],
    name = words.trim().toLowerCase();
  // A name is looked for in every folder. Files chosen but out of sight are never moved.
  const shown = name ? docs.filter((d) => d.name.toLowerCase().includes(name)) : inside(docs, shelf);
  const moving = chosen.filter((id) => shown.some((d) => d.id === id));
  const canMove = canAdd && !!folders.data?.length;
  const find = (e: FormEvent) => {
    e.preventDefault();
    if (words.trim() && !look.isPending) look.mutate(words.trim());
  };

  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setOver(canAdd);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={drop}
      className={over ? "rounded outline-2 outline-accent" : ""}
    >
      <div className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h2 className="m-0 text-base font-semibold">Documents</h2>
        <div className="flex flex-wrap items-center gap-2">
          {docs.length > 0 && (
            <form role="search" onSubmit={find} className="flex items-center gap-2">
              <input
                type="search"
                aria-label="Search documents"
                placeholder="File name, or words inside"
                maxLength={200}
                value={words}
                onChange={(e) => {
                  setWords(e.target.value);
                  look.reset();
                }}
                className="w-56 rounded border border-line bg-page px-3 py-1.5 text-[13px] text-ink"
              />
              <Button quiet type="submit" disabled={!words.trim() || look.isPending}>
                <Search size={14} aria-hidden />
                Search inside files
              </Button>
            </form>
          )}
          {canAdd && (
            <>
              <input
                ref={picker}
                type="file"
                multiple
                accept=".pdf,.docx"
                aria-label="Choose files"
                className="hidden"
                onChange={(e) => {
                  void add([...(e.target.files ?? [])]);
                  e.target.value = "";
                }}
              />
              <Button onClick={() => picker.current?.click()}>Add files</Button>
            </>
          )}
        </div>
      </div>
      {(look.isPending || look.error || look.data) && <Found projectId={project.id} look={look} docs={docs} />}
      <div className="flex gap-x-8 gap-y-4 max-md:flex-col">
        {folders.data && (
          <Folders
            project={project}
            docs={docs}
            folders={folders.data}
            canEdit={canAdd}
            shelf={name ? "" : shelf}
            onShelf={(s) => {
              setOpen(s);
              setWords("");
              look.reset();
              setChosen([]);
            }}
          />
        )}
        <div className="min-w-0 flex-1">
          {folders.error && <Problem error={folders.error} retry={() => void folders.refetch()} />}
          {!name && folder && (
            <FolderHead
              key={folder.id}
              projectId={project.id}
              folder={folder}
              files={inside(docs, folder.id).length}
              canEdit={canAdd && !!list.data}
              onGone={() => setOpen("all")}
            />
          )}
          {canMove && moving.length > 0 && (
            <MoveBar projectId={project.id} ids={moving} folders={folders.data!} onDone={() => setChosen([])} />
          )}
          <ul aria-live="polite" className="m-0 list-none p-0">
            {sending.map((s) => (
              <li key={s.key} className="flex justify-between gap-4 border-t border-line py-2.5">
                <span className="truncate">{s.name}</span>
                {s.problem ? (
                  <Label look="warn">{s.problem}</Label>
                ) : (
                  <span className="text-sm text-soft">Uploading…</span>
                )}
              </li>
            ))}
          </ul>
          {list.isPending && <Waiting>Loading documents…</Waiting>}
          {list.error && <Problem error={list.error} retry={() => void list.refetch()} />}
          {list.data && shown.length === 0 && sending.length === 0 && (
            <p className="m-0 text-soft">
              {name
                ? "No file has that in its name."
                : docs.length
                  ? "Nothing is in here yet."
                  : canAdd
                    ? "Add PDF or Word files, or drop them here. Scanned pages are read too."
                    : "No documents have been added yet."}
            </p>
          )}
          <ul className="m-0 list-none p-0">
            {shown.map((d) => (
              <li
                key={d.id}
                className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-t border-line py-2.5"
              >
                <span className="flex min-w-0 items-baseline gap-2.5">
                  {canMove && (
                    <input
                      type="checkbox"
                      aria-label={`Choose ${d.name}`}
                      checked={chosen.includes(d.id)}
                      onChange={(e) =>
                        setChosen((c) => (e.target.checked ? [...c, d.id] : c.filter((x) => x !== d.id)))
                      }
                    />
                  )}
                  <span className="min-w-0 truncate">
                    {d.status === "ready" ? (
                      <Link
                        to="/projects/$projectId/file"
                        params={{ projectId: project.id }}
                        search={{ document: d.id }}
                        className="text-ink no-underline hover:underline"
                      >
                        {d.name}
                      </Link>
                    ) : (
                      d.name
                    )}
                  </span>
                  {d.pages > 0 && (
                    <span className="shrink-0 text-sm text-soft">
                      {d.pages} {d.pages === 1 ? "page" : "pages"}
                    </span>
                  )}
                  {(name || shelf === "all") && d.folderId && (
                    <span className="shrink-0 text-sm text-soft">
                      {folders.data?.find((f) => f.id === d.folderId)?.name}
                    </span>
                  )}
                </span>
                <div className="flex flex-wrap items-start justify-end gap-x-3 gap-y-2">
                  <Status d={d} />
                  {canAdd && d.status === "needs_password" && <Unlock projectId={project.id} d={d} />}
                  {d.status === "ready" && <SaveFile projectId={project.id} id={d.id} name={d.name} />}
                  {canAdd && <TrashFile projectId={project.id} id={d.id} name={d.name} />}
                </div>
              </li>
            ))}
          </ul>
          <FilesInTrash projectId={project.id} canEdit={canAdd} />
        </div>
      </div>
    </div>
  );
}

/** Passages that match. Each opens its file at the page, with the words marked. */
function Found({
  projectId,
  look,
  docs,
}: {
  projectId: string;
  look: { isPending: boolean; error: unknown; data?: DocumentHits };
  docs: Document[];
}) {
  // The search index can hold a file that is still being read. It can't be opened yet.
  const hits = look.data?.hits.filter((h) => docs.some((d) => d.id === h.documentId && d.status === "ready")) ?? [];
  return (
    <section aria-label="Inside files" className="mb-6 rounded border border-line px-4 py-3">
      <h3 className="m-0 text-sm font-semibold">Inside files</h3>
      {look.isPending && <Waiting>Searching inside files…</Waiting>}
      {look.error ? <Problem error={look.error} /> : null}
      {look.data && (
        <div role="status" className="text-[13px] text-soft">
          {hits.length === 0
            ? "Nothing was found inside the files."
            : `The ${hits.length === 1 ? "closest passage" : `${hits.length} closest passages`}, best first.`}
          {look.data.keywordOnly && " Only exact words were searched this time, so some may be missing."}
        </div>
      )}
      {hits.length > 0 && (
        <ul className="m-0 mt-2 max-h-[45vh] list-none overflow-y-auto p-0">
          {hits.map((h) => (
            <li key={h.passageId} className="border-t border-line py-2">
              <Link
                to="/projects/$projectId/file"
                params={{ projectId }}
                search={{ passage: h.passageId }}
                className="text-ink"
              >
                {h.name}
                {/\.docx$/i.test(h.name) ? "" : `, page ${h.page}`}
              </Link>
              <p className="m-0 mt-0.5 line-clamp-3 text-[13px] text-soft wrap-anywhere">{h.text}</p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
