import { core, type Document, type Project, read } from "@legalai/api-client";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type DragEvent, useRef, useState } from "react";
import { Button, Label, Paperclip, Problem, Waiting } from "./ui";

const LIMIT = 200 * 1024 * 1024;

/** Says what is wrong with a file before anything is sent. */
export function refuse(file: { name: string; size: number }): string | undefined {
  if (!/\.(pdf|docx)$/i.test(file.name)) return "Only PDF and Word (.docx) files can be read.";
  if (file.size === 0) return "This file is empty.";
  if (file.size > LIMIT) return "This file is larger than 200 MB.";
}

/** The file goes straight to storage with a link that works once, for this size. */
export async function upload(projectId: string, file: File): Promise<void> {
  const params = { path: { projectId } };
  const made = await read(core.POST("/v1/projects/{projectId}/documents", { params, body: { name: file.name, bytes: file.size } }));
  const sent = await fetch(made.uploadUrl, { method: "PUT", body: file, credentials: "omit", referrerPolicy: "no-referrer" });
  if (!sent.ok) throw new Error("the file could not be stored");
  await read(core.POST("/v1/projects/{projectId}/documents/{documentId}/uploaded", { params: { path: { projectId, documentId: made.id } } }));
}

const busy: Partial<Record<Document["status"], string>> = { uploading: "Uploading…", checking: "Checking the file…", reading: "Reading pages…", indexing: "Making it searchable…" };

export function Status({ d }: { d: Document }) {
  if (d.status === "failed") return <Label look="gap">{d.problem}</Label>;
  if (d.status !== "ready") return <span className="text-sm text-soft">{busy[d.status]}</span>;
  if (d.warnings.length === 0) return <Label look="ok">Ready</Label>;
  return (
    <details className="text-sm"><summary className="cursor-pointer"><Label look="warn">Ready, check {d.warnings.length} {d.warnings.length === 1 ? "page" : "pages"}</Label></summary>
      <ul className="mt-2 list-none p-0 text-soft">{d.warnings.map((w) => <li key={w}>{w}</li>)}</ul></details>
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
    setProblems(files.flatMap((f) => refuse(f) ? [`${f.name}: ${refuse(f)}`] : []));
    setDone(0);
    setLeft(good.length);
    for (const f of good) {
      try { await upload(projectId, f); setDone((n) => n + 1); } catch { setProblems((p) => [...p, `${f.name}: The upload didn't finish. Add the file again.`]); }
      setLeft((n) => n - 1);
    }
    void cache.invalidateQueries({ queryKey: ["documents", projectId] });
  };
  return <>
    <input ref={picker} type="file" multiple accept=".pdf,.docx" aria-label="Choose files" className="hidden" onChange={(e) => { void add([...(e.target.files ?? [])]); e.target.value = ""; }} />
    <Button quiet disabled={left > 0} onClick={() => picker.current?.click()}><Paperclip size={14} aria-hidden />Files</Button>
    {(left > 0 || done > 0 || problems.length > 0) && <div role="status" className="order-last w-full text-[13px] text-soft">
      {left > 0 ? `Uploading ${left} ${left === 1 ? "file" : "files"}…` : done > 0 && `${done} ${done === 1 ? "file" : "files"} added to Documents. Answers can use ${done === 1 ? "it" : "them"} once ${done === 1 ? "it has" : "they have"} been read.`}
      {problems.map((p) => <p key={p} className="m-0 text-warn">{p}</p>)}
    </div>}
  </>;
}

type Sending = { key: number; name: string; problem?: string };

export function Documents({ project }: { project: Project }) {
  const cache = useQueryClient();
  const key = ["documents", project.id];
  const list = useQuery<Document[]>({
    queryKey: key,
    queryFn: async () => (await read(core.GET("/v1/projects/{projectId}/documents", { params: { path: { projectId: project.id } } }))).documents,
    // Ask again only while something is still being read.
    refetchInterval: (q) => (q.state.data?.some((d) => d.status !== "ready" && d.status !== "failed") ? 1500 : false),
  });
  const [sending, setSending] = useState<Sending[]>([]);
  const [over, setOver] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const next = useRef(0);
  const canAdd = project.role !== "viewer" && project.status === "active";

  const add = async (files: File[]) => {
    const jobs = files.map((file) => ({ file, key: next.current++, problem: refuse(file) }));
    setSending((s) => [...s.filter((x) => !x.problem), ...jobs.map(({ file, key, problem }) => ({ key, name: file.name, problem }))]);
    const queue = jobs.filter((j) => !j.problem);
    const worker = async () => {
      for (let j = queue.shift(); j; j = queue.shift()) {
        const { key: k, file } = j;
        try {
          await upload(project.id, file);
          setSending((s) => s.filter((x) => x.key !== k));
        } catch {
          setSending((s) => s.map((x) => (x.key === k ? { ...x, problem: "The upload didn't finish. Add the file again." } : x)));
        }
        void cache.invalidateQueries({ queryKey: key });
      }
    };
    await Promise.all([worker(), worker(), worker()]); // three at a time
  };
  const drop = (e: DragEvent) => { e.preventDefault(); setOver(false); if (canAdd) void add([...e.dataTransfer.files]); };

  return (
    <div onDragOver={(e) => { e.preventDefault(); setOver(canAdd); }} onDragLeave={() => setOver(false)} onDrop={drop} className={over ? "rounded outline-2 outline-accent" : ""}>
      <div className="mb-3 flex items-center justify-between gap-4">
        <h2 className="m-0 text-base font-semibold">Documents</h2>
        {canAdd && <><input ref={picker} type="file" multiple accept=".pdf,.docx" aria-label="Choose files" className="hidden" onChange={(e) => { void add([...(e.target.files ?? [])]); e.target.value = ""; }} /><Button onClick={() => picker.current?.click()}>Add files</Button></>}
      </div>
      <ul aria-live="polite" className="m-0 list-none p-0">{sending.map((s) => <li key={s.key} className="flex justify-between gap-4 border-t border-line py-2.5"><span className="truncate">{s.name}</span>{s.problem ? <Label look="warn">{s.problem}</Label> : <span className="text-sm text-soft">Uploading…</span>}</li>)}</ul>
      {list.isPending && <Waiting>Loading documents…</Waiting>}
      {list.error && <Problem error={list.error} retry={() => void list.refetch()} />}
      {list.data?.length === 0 && sending.length === 0 && <p className="text-soft">{canAdd ? "Add PDF or Word files, or drop them here. Scanned pages are read too." : "No documents have been added yet."}</p>}
      <ul className="m-0 list-none p-0">{list.data?.map((d) => <li key={d.id} className="flex items-start justify-between gap-4 border-t border-line py-2.5"><span className="min-w-0 truncate">{d.name}{d.pages > 0 && <span className="ml-2 text-sm text-soft">{d.pages} {d.pages === 1 ? "page" : "pages"}</span>}</span><Status d={d} /></li>)}</ul>
    </div>
  );
}
