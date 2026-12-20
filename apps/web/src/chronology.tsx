import { agents, type Finding, type FoundDate, type Project, read, type Review, type Run, type RunDetail, type Source } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { ExportButtons } from "./export";
import { day } from "./format";
import { SourcePanel } from "./thread";
import { ArrowUpDown, Button, Eyebrow, Flag, Label, Problem, Search, Waiting } from "./ui";

const active = (r?: Run) => r !== undefined && ["planning", "waiting", "working"].includes(r.status);
const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

/** A day as the document gives it. A missing year is said, never guessed. */
export const when = (d: FoundDate) => d.noYear
  ? `${new Date(`${d.day}T00:00:00`).toLocaleDateString("en-IN", { day: "numeric", month: "long" })}, year not stated`
  : day(`${d.day}T00:00:00`);

const asSource = (d: FoundDate): Source => ({ kind: "file", passageId: d.passageId, title: d.documentName, citations: [], decided: "", paragraph: 0, page: d.page });

export function SourceLink({ date, onOpen }: { date: FoundDate; onOpen: (s: Source) => void }) {
  return <button type="button" onClick={() => onOpen(asSource(date))} className="cursor-pointer border-0 bg-transparent p-0 text-left text-[13px] text-ink underline decoration-line underline-offset-2 hover:decoration-ink">{date.documentName}, page {date.page}</button>;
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
    <section aria-label="Chronology task" className="my-4 rounded border border-line p-4">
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
      <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9"><div className="mx-auto max-w-[960px]">
        <div className="flex items-center justify-between gap-4"><h2 className="m-0 text-base font-semibold">Dates</h2><span className="ml-auto">{!!dates.data?.length && <ExportButtons path={`/v1/projects/${project.id}/dates/export`} name={`${project.name}, chronology`} />}</span>{canEdit && runs.isSuccess && !active(last) && <Button disabled={start.isPending} onClick={() => start.mutate()}>{last ? "Read the documents again" : "Build chronology"}</Button>}</div>
        <p className="m-0 mt-1 text-sm text-soft">Dates written in this matter's documents, in the document's own words. Time limits such as “within fifteen days” and dates in Hindi are not found yet.</p>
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

/** Most serious first. "short" is the label in the table; "next" says what to do. */
const findingWords: Record<Finding["kind"], { title: string; short: string; next: string; rank: number }> = {
  possible_deadline: { title: "Possible deadline", short: "Check who must act", next: "Check the date and who must act, then confirm it.", rank: 0 },
  year_missing: { title: "Date without a year", short: "Find the year", next: "Find out which year is meant before you rely on it.", rank: 1 },
};
type Order = "serious" | "date";

/** The findings to show, for what was typed and chosen. */
export function pick(all: Finding[], words: string, openOnly: boolean, order: Order): Finding[] {
  const w = words.trim().toLowerCase();
  return all.filter((f) => (!openOnly || f.review === "open") && (!w || `${findingWords[f.kind].title} ${f.date.sentence} ${f.date.documentName}`.toLowerCase().includes(w)))
    .sort((a, b) => (order === "serious" ? findingWords[a.kind].rank - findingWords[b.kind].rank : 0) || a.date.day.localeCompare(b.date.day));
}

export function Findings({ project }: { project: Project }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const [words, setWords] = useState("");
  const [openOnly, setOpenOnly] = useState(false);
  const [order, setOrder] = useState<Order>("serious");
  const canEdit = project.role !== "viewer" && project.status === "active";
  const key = ["findings", project.id];
  const found = useQuery<Finding[]>({ queryKey: key, queryFn: async () => (await read(agents.GET("/v1/projects/{projectId}/findings", { params: { path: { projectId: project.id } } }))).findings });
  const review = useMutation({ mutationFn: ({ id, to }: { id: string; to: Review }) => read(agents.PUT("/v1/findings/{itemId}/review", { params: { path: { itemId: id } }, body: { review: to } })), onSuccess: () => cache.invalidateQueries({ queryKey: key }) });
  const shown = pick(found.data ?? [], words, openOnly, order);
  const head = (text: string, wide = "") => <th scope="col" className={`border-b border-line px-2 pb-2 text-left align-bottom ${wide}`}><Eyebrow as="p">{text}</Eyebrow></th>;
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9"><div className="mx-auto max-w-[960px]">
        <h2 className="sr-only">Findings</h2>
        {found.isPending && <Waiting>Loading findings…</Waiting>}
        {found.error && <Problem error={found.error} retry={() => void found.refetch()} />}
        {review.error && <Problem error={review.error} />}
        {found.data?.length === 0 && <p className="text-soft">Nothing yet. Build a chronology under Dates to look for deadlines and unclear dates.</p>}
        {!!found.data?.length && <>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <label className="flex w-full max-w-[310px] items-center gap-2 rounded border border-line px-2.5 py-1.5 text-soft focus-within:border-soft"><Search size={14} aria-hidden /><input type="search" aria-label="Search findings" placeholder="Search findings" value={words} onChange={(e) => setWords(e.target.value)} className="min-w-0 flex-1 bg-transparent text-ink outline-none placeholder:text-soft" /></label>
            <div className="flex flex-wrap items-center gap-3 text-[13px]"><ExportButtons path={`/v1/projects/${project.id}/findings/export`} name={`${project.name}, findings`} />
              <label className="flex items-center gap-1.5 text-soft"><input type="checkbox" checked={openOnly} onChange={(e) => setOpenOnly(e.target.checked)} className="accent-act" />Not reviewed only</label>
              <label className="flex items-center gap-1.5 rounded border border-line px-2 py-1.5 font-medium"><ArrowUpDown size={13} aria-hidden /><span className="sr-only">Order</span><select value={order} onChange={(e) => setOrder(e.target.value as Order)} className="bg-page text-ink"><option value="serious">Most serious</option><option value="date">Earliest date</option></select></label>
            </div>
          </div>
          {shown.length === 0 ? <p className="text-soft">No finding matches.</p> : <div className="overflow-x-auto"><table className="w-full min-w-[620px] border-collapse"><thead><tr>{head("Finding")}{head("Found by", "w-[130px]")}{head("Next step", "w-[150px]")}<th scope="col" className="w-[170px] border-b border-line"><span className="sr-only">Your review</span></th></tr></thead>
            <tbody>{shown.map((f) => <tr key={f.id} className={`align-top ${f.review === "dismissed" ? "opacity-60" : ""}`}>
              <td className="border-b border-line px-2 py-3"><div className="flex gap-3"><span aria-hidden="true" className="flex size-6 shrink-0 items-center justify-center rounded bg-gap-bg text-gap"><Flag size={12} /></span>
                <div><p className="m-0 font-medium">{findingWords[f.kind].title}: {when(f.date)}</p><p className="my-0.5">{f.date.sentence}</p><SourceLink date={f.date} onOpen={setSource} /></div></div></td>
              <td className="border-b border-line px-2 py-3 text-soft">Chronology</td>
              <td className="border-b border-line px-2 py-3">{f.review === "open" && <span title={findingWords[f.kind].next}><Label look="warn">{findingWords[f.kind].short}</Label></span>}</td>
              <td className="border-b border-line px-2 py-2.5"><div className="flex justify-end"><Decide review={f.review} can={canEdit} onChange={(to) => review.mutate({ id: f.id, to })} /></div></td></tr>)}</tbody></table></div>}
        </>}
      </div></main>
      {source && <SourcePanel projectId={project.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}
