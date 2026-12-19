import { agents, type Finding, type FoundDate, type Project, read, type Review, type Run, type RunDetail, type Source } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { day } from "./format";
import { SourcePanel } from "./thread";
import { Button, Label, Problem, Waiting } from "./ui";

const active = (r?: Run) => r !== undefined && ["planning", "waiting", "working"].includes(r.status);
const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

/** A day as the document gives it. A missing year is said, never guessed. */
export const when = (d: FoundDate) => d.noYear
  ? `${new Date(`${d.day}T00:00:00`).toLocaleDateString("en-IN", { day: "numeric", month: "long" })}, year not stated`
  : day(`${d.day}T00:00:00`);

const asSource = (d: FoundDate): Source => ({ kind: "file", passageId: d.passageId, title: d.documentName, citations: [], decided: "", paragraph: 0, page: d.page });

export function SourceLink({ date, onOpen }: { date: FoundDate; onOpen: (s: Source) => void }) {
  return <button type="button" onClick={() => onOpen(asSource(date))} className="cursor-pointer border-0 bg-transparent p-0 text-left text-sm text-accent underline">{date.documentName}, page {date.page}</button>;
}

function Decide({ review, can, onChange }: { review: Review; can: boolean; onChange: (r: Review) => void }) {
  if (review !== "open") return <span className="flex items-center gap-2"><Label look={review === "confirmed" ? "ok" : "plain"}>{review === "confirmed" ? "Confirmed" : "Dismissed"}</Label>{can && <Button quiet onClick={() => onChange("open")}>Undo</Button>}</span>;
  return can ? <span className="flex gap-2"><Button quiet onClick={() => onChange("confirmed")}>Confirm</Button><Button quiet onClick={() => onChange("dismissed")}>Dismiss</Button></span> : <Label>Not reviewed</Label>;
}

const partWords: Record<RunDetail["parts"][number]["status"], string> = { waiting: "Waiting", reading: "Reading", sorting: "Sorting dates", done: "Done", partial: "Check this", failed: "Could not be read", stopped: "Stopped" };

export function RunCard({ run, canEdit }: { run: Run; canEdit: boolean }) {
  const cache = useQueryClient();
  const params = { path: { runId: run.id } };
  const detail = useQuery<RunDetail>({ queryKey: ["run", run.id, run.status], queryFn: () => read(agents.GET("/v1/runs/{runId}", { params })), refetchInterval: active(run) ? 1500 : false });
  const settle = () => Promise.all([cache.invalidateQueries({ queryKey: ["runs", run.projectId] }), cache.invalidateQueries({ queryKey: ["waiting"] })]);
  const approve = useMutation({ mutationFn: () => read(agents.POST("/v1/runs/{runId}/approve", { params })), onSuccess: settle });
  const stop = useMutation({ mutationFn: () => read(agents.POST("/v1/runs/{runId}/stop", { params })), onSuccess: settle });
  const parts = detail.data?.parts ?? [];
  const done = detail.data?.run.filesDone ?? run.filesDone;
  const title = run.status === "waiting" ? `Read ${count(run.files, "document")}, ${count(run.pages, "page")}?`
    : run.status === "planning" ? "Planning the task…" : run.status === "working" ? `Reading documents: ${done} of ${run.files} done`
    : run.status === "failed" ? run.problem : run.status === "stopped" ? `Stopped after ${done} of ${run.files} documents` : `Read ${count(run.files, "document")}`;
  return (
    <section aria-label="Chronology task" className="my-4 rounded-lg border border-line p-4">
      <div className="flex items-start justify-between gap-4">
        <p role="status" className="m-0 font-medium">{title}</p>
        {canEdit && active(run) && <div className="flex gap-2">{run.status === "waiting" && <Button disabled={approve.isPending || approve.isSuccess} onClick={() => approve.mutate()}>Start reading</Button>}<Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>{run.status === "waiting" ? "Cancel" : "Stop"}</Button></div>}
      </div>
      {run.status === "waiting" && <p className="m-0 mt-1 text-sm text-soft">Each date found will be listed with the sentence it comes from. Nothing starts until you agree.</p>}
      {run.status === "stopped" && <p className="m-0 mt-1 text-sm text-soft">{run.problem || "The dates found before that are kept."}</p>}
      {(approve.error ?? stop.error) && <Problem error={approve.error ?? stop.error} />}
      {parts.length > 0 && <details className="mt-3 text-sm" open={active(run)}><summary className="cursor-pointer text-soft">What it reads</summary>
        <ul className="m-0 mt-2 list-none p-0">{parts.map((p) => <li key={p.id} className="flex justify-between gap-4 border-t border-line py-1.5"><span className="min-w-0 truncate">{p.documentName} <span className="text-soft">{count(p.pages, "page")}</span></span>
          <span className="shrink-0 text-right">{p.status === "partial" || p.status === "failed" ? <Label look="warn">{partWords[p.status]}</Label> : <span className="text-soft">{partWords[p.status]}</span>}{p.status !== "waiting" && p.status !== "reading" && p.status !== "failed" && <span className="ml-2">{count(p.dates, "date")}</span>}{p.note && <span className="block text-soft">{p.note}</span>}</span></li>)}</ul></details>}
    </section>
  );
}

const kindWords: Record<FoundDate["kind"], string> = { event: "", deadline: "Possible deadline", reference: "Reference", unsorted: "Not sorted" };

export function Dates({ project }: { project: Project }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const [references, setReferences] = useState(false);
  const canEdit = project.role !== "viewer" && project.status === "active";
  const path = { projectId: project.id };
  const runs = useQuery<Run[]>({ queryKey: ["runs", project.id], queryFn: async () => (await read(agents.GET("/v1/projects/{projectId}/runs", { params: { path } }))).runs, refetchInterval: (q) => (active(q.state.data?.[0]) ? 1500 : false) });
  const last = runs.data?.[0];
  // A new status or a finished document means new dates to show.
  const dates = useQuery<FoundDate[]>({ queryKey: ["dates", project.id, last?.status, last?.filesDone], placeholderData: (old) => old, queryFn: async () => (await read(agents.GET("/v1/projects/{projectId}/dates", { params: { path } }))).dates });
  const start = useMutation({ mutationFn: () => read(agents.POST("/v1/projects/{projectId}/runs", { params: { path }, body: { id: crypto.randomUUID(), recipe: "chronology" } })), onSuccess: () => cache.invalidateQueries({ queryKey: ["runs", project.id] }) });
  const review = useMutation({ mutationFn: ({ id, to }: { id: string; to: Review }) => read(agents.PUT("/v1/dates/{itemId}/review", { params: { path: { itemId: id } }, body: { review: to } })), onSuccess: () => cache.invalidateQueries({ queryKey: ["dates", project.id] }) });
  const main = dates.data?.filter((d) => d.kind !== "reference") ?? [];
  const other = dates.data?.filter((d) => d.kind === "reference") ?? [];
  const row = (d: FoundDate) => (
    <li key={d.id} className={`grid grid-cols-[150px_1fr_auto] items-start gap-4 border-t border-line py-3 ${d.review === "dismissed" ? "opacity-60" : ""}`}>
      <span className="font-medium">{when(d)}{kindWords[d.kind] && <span className="mt-1 block"><Label look={d.kind === "deadline" ? "warn" : "plain"}>{kindWords[d.kind]}</Label></span>}</span>
      <span><span className="block">{d.sentence}</span><SourceLink date={d} onOpen={setSource} /></span>
      <Decide review={d.review} can={canEdit} onChange={(to) => review.mutate({ id: d.id, to })} />
    </li>);
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-10 py-8"><div className="mx-auto max-w-[860px]">
        <div className="flex items-center justify-between gap-4"><h1 className="m-0 text-lg font-semibold">Dates</h1>{canEdit && runs.isSuccess && !active(last) && <Button disabled={start.isPending} onClick={() => start.mutate()}>{last ? "Read the documents again" : "Build chronology"}</Button>}</div>
        <p className="m-0 mt-1 text-sm text-soft">Dates written in this project's documents, in the document's own words. Time limits such as “within fifteen days” and dates in Hindi are not found yet.</p>
        {start.error && <Problem error={start.error} />}
        {runs.error && <Problem error={runs.error} retry={() => void runs.refetch()} />}
        {review.error && <Problem error={review.error} />}
        {last && <RunCard run={last} canEdit={canEdit} />}
        {dates.isPending && <Waiting>Loading dates…</Waiting>}
        {dates.error && <Problem error={dates.error} retry={() => void dates.refetch()} />}
        {dates.data?.length === 0 && !active(last) && <p className="mt-6 text-soft">{last?.status === "finished" ? "No dates were found in these documents." : canEdit ? "Add documents first, then build a chronology from them." : "No chronology has been built yet."}</p>}
        <ol className="m-0 mt-4 list-none p-0">{main.map(row)}</ol>
        {other.length > 0 && <section className="mt-6"><Button quiet aria-expanded={references} onClick={() => setReferences(!references)}>{references ? "Hide" : "Show"} {count(other.length, "date")} that only identify a law, form or judgment</Button>{references && <ol className="m-0 mt-3 list-none p-0">{other.map(row)}</ol>}</section>}
      </div></main>
      {source && <SourcePanel projectId={project.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

const findingWords: Record<Finding["kind"], { title: string; next: string }> = {
  possible_deadline: { title: "Possible deadline", next: "Check the date and who must act, then confirm it." },
  year_missing: { title: "Date without a year", next: "Find out which year is meant before you rely on it." },
};

export function Findings({ project }: { project: Project }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const canEdit = project.role !== "viewer" && project.status === "active";
  const key = ["findings", project.id];
  const found = useQuery<Finding[]>({ queryKey: key, queryFn: async () => (await read(agents.GET("/v1/projects/{projectId}/findings", { params: { path: { projectId: project.id } } }))).findings });
  const review = useMutation({ mutationFn: ({ id, to }: { id: string; to: Review }) => read(agents.PUT("/v1/findings/{itemId}/review", { params: { path: { itemId: id } }, body: { review: to } })), onSuccess: () => cache.invalidateQueries({ queryKey: key }) });
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-10 py-8"><div className="mx-auto max-w-[860px]">
        <h1 className="m-0 text-lg font-semibold">Findings</h1>
        <p className="m-0 mt-1 mb-4 text-sm text-soft">Points in the documents that need a lawyer. Each one opens at its source.</p>
        {found.isPending && <Waiting>Loading findings…</Waiting>}
        {found.error && <Problem error={found.error} retry={() => void found.refetch()} />}
        {review.error && <Problem error={review.error} />}
        {found.data?.length === 0 && <p className="text-soft">Nothing yet. Build a chronology under Dates to look for deadlines and unclear dates.</p>}
        <ul className="m-0 list-none p-0">{found.data?.map((f) => <li key={f.id} className={`flex justify-between gap-6 border-t border-line py-3 ${f.review === "dismissed" ? "opacity-60" : ""}`}>
          <div><p className="m-0 font-medium">{findingWords[f.kind].title}: {when(f.date)}</p><p className="my-1">{f.date.sentence}</p><p className="m-0 mb-1 text-sm text-soft">{findingWords[f.kind].next}</p><SourceLink date={f.date} onOpen={setSource} /></div>
          <div className="shrink-0"><Decide review={f.review} can={canEdit} onChange={(to) => review.mutate({ id: f.id, to })} /></div></li>)}</ul>
      </div></main>
      {source && <SourcePanel projectId={project.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}
