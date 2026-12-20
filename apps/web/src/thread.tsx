import { core, type Judgment, type LaterTreatment, type LookIn, type PassageView, type Project, type Question, read, research, type Source, type Thread } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type KeyboardEvent, useEffect, useRef, useState } from "react";
import { useThreads } from "./data";
import { caseTitle, citation, day, laterLabel, laterMark, place } from "./format";
import { AttachFiles } from "./documents";
import { Button, Label, Mark, Panel, Problem, Send, TriangleAlert, Waiting } from "./ui";
import { useAnswer } from "./useAnswer";

type Asked = { text: string; confirmed?: boolean; lookIn?: LookIn };

const places: Record<LookIn, string> = { both: "Case files and law", files: "Case files only", law: "Law only" };

/** Asks in a thread, or starts one. A retry after a failure reuses the same id,
 *  so the question can never be asked twice. */
export function useAsk(projectId: string, threadId: string | undefined, done: (threadId: string) => void) {
  const queries = useQueryClient();
  const attempt = useRef<{ key: string; id: string }>(undefined);
  return useMutation({
    mutationFn: ({ text, confirmed = false, lookIn = "both" }: Asked) => {
      const key = JSON.stringify([projectId, threadId, text, confirmed, lookIn]);
      if (attempt.current?.key !== key) attempt.current = { key, id: crypto.randomUUID() };
      return read(research.POST("/v1/projects/{projectId}/questions", { params: { path: { projectId } }, body: { id: attempt.current.id, threadId, text, confirmed, lookIn } }));
    },
    onSuccess: async (r) => {
      attempt.current = undefined;
      await Promise.all([queries.invalidateQueries({ queryKey: ["thread", r.threadId] }), queries.invalidateQueries({ queryKey: ["threads", projectId] })]);
      done(r.threadId);
    },
  });
}

/** The reply box. With a matter it also takes files, which go to Documents. */
export function AskBox({ label, onAsk, busy, error, project }: { label: string; onAsk: (text: string, lookIn: LookIn) => Promise<unknown>; busy: boolean; error: unknown; project?: Project }) {
  const [text, setText] = useState("");
  const [lookIn, setLookIn] = useState<LookIn>("both");
  const send = async (e?: FormEvent) => {
    e?.preventDefault();
    if (!text.trim() || busy) return;
    try { await onAsk(text.trim(), lookIn); setText(""); } catch { /* shown below; the text is kept */ }
  };
  const keys = (e: KeyboardEvent) => { if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); void send(); } };
  return (
    <form onSubmit={send}>
      {error ? <Problem error={error} /> : null}
      <div className="rounded border border-line bg-page p-3 focus-within:border-soft">
        <textarea aria-label={label} placeholder={`${label}…`} rows={2} maxLength={2000} value={text} onChange={(e) => setText(e.target.value)} onKeyDown={keys} className="block w-full resize-none bg-transparent outline-none placeholder:text-soft" />
        <div className="mt-2 flex items-end justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            {project && <AttachFiles projectId={project.id} />}
            <label className="text-[13px] text-soft">Look in <select value={lookIn} onChange={(e) => setLookIn(e.target.value as LookIn)} className="rounded border border-line bg-page px-1.5 py-1.5 text-ink">{(Object.keys(places) as LookIn[]).map((p) => <option key={p} value={p}>{places[p]}</option>)}</select></label>
          </div>
          <Send disabled={busy || !text.trim()} />
        </div>
      </div>
    </form>
  );
}

export function QuestionBlock({ question, onSource, onConfirm, onEnd, onStop }: { question: Question; onSource: (s: Source) => void; onConfirm: () => void; onEnd: () => void; onStop: () => void }) {
  const a = useAnswer(question, onEnd);
  const n = a.paragraphs.length;
  return (
    <article className="mb-8">
      <h2 className="mb-4 ml-auto w-fit max-w-[85%] whitespace-pre-wrap rounded bg-side px-4 py-3 text-sm font-normal">{question.text}</h2>
      <div className="flex gap-3"><span className="mt-0.5"><Mark /></span><div className="min-w-0 flex-1">
      {a.paragraphs.map((p) => (
        <div key={p.number} className="mb-4">
          <p className="m-0">{p.text}</p>
          <ul className="mt-2 flex list-none flex-wrap gap-2 p-0">
            {p.sources.map((s) => (
              <li key={s.passageId}>
                <button type="button" onClick={() => onSource(s)} className="cursor-pointer rounded border border-line bg-page px-2 py-1 text-left text-xs text-ink hover:bg-side">
                  {s.kind === "file" ? `${s.title}, ${place(s)}` : `${caseTitle(s.title)}, ${citation(s.citations[0] ?? "")}, ${place(s)}`}
                  {laterMark(s.later) && <span className={s.later?.checked ? "mt-1 flex items-center gap-1 font-medium text-warn" : "mt-1 block text-soft"}>{s.later?.checked && <TriangleAlert size={12} aria-hidden />}{laterMark(s.later)}</span>}
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
      <div role="status" className="text-sm text-soft">
        {a.lost && <p>The connection to this answer was closed. Reload the page to check your access.</p>}
        {!a.lost && a.status === "running" && <div className="flex items-center gap-3"><span>{n ? "Checking the next point against its source…" : "Reading judgments and checking sources…"}</span><Button quiet onClick={onStop}>Stop</Button></div>}
        {a.status === "nothing_found" && <p>No answer that we could support with a source. Try naming the Act, the section or the key facts.</p>}
        {a.status === "refused" && <p>This isn't something legalAI does. It helps with legal research, case files, drafting and contracts.</p>}
        {a.status === "needs_confirmation" && <div className="flex flex-wrap items-center gap-3"><span>Is this question for your matter?</span><Button onClick={onConfirm}>Yes, it's for my matter</Button></div>}
        {a.status === "stopped" && <p>Stopped. Anything shown above was already checked.</p>}
        {a.status === "failed" && <p>The answer couldn't be finished. Anything shown above was already checked. Ask again to retry.</p>}
        {a.removed > 0 && <p className="mt-1">{a.removed} {a.removed === 1 ? "point" : "points"} removed: no supporting source found.</p>}
        {a.keywordOnly && <p className="mt-1">Only exact words were searched this time, so some cases may be missing.</p>}
      </div>
      </div></div>
    </article>
  );
}

const caseLine = (j: Judgment) => `${caseTitle(j.title)}, ${citation(j.citations[0] ?? "")}`;

/** What later judgments did to this one. It never says a judgment is good law,
 *  only what was found and how much was read. */
export function Later({ later }: { later: LaterTreatment | undefined }) {
  if (!later || later.judgmentsChecked === 0) return <p className="mt-2"><Label look="warn">Later treatment not checked</Label></p>;
  const read = `${later.judgmentsChecked.toLocaleString("en-IN")} Supreme Court judgments read, up to ${day(later.checkedUntil)}`;
  return (
    <section aria-label="Later treatment" className="mt-2 text-sm">
      {later.events.length === 0 && <p className="m-0">No negative treatment found in our library.</p>}
      <ul className="m-0 max-h-[38vh] list-none overflow-y-auto p-0">{later.events.map((e) => (
        <li key={e.passageId + e.kind + (e.by?.title ?? "")} className="mb-2 rounded bg-warn-bg px-3 py-2">
          <p className="m-0 flex items-center gap-1.5 font-medium text-warn"><TriangleAlert size={13} aria-hidden />{laterLabel(e.kind, e.confirmed)}</p>
          <p className="m-0">{e.by ? `By ${caseLine(e.by)} (${day(e.by.decided)})` : `Noted in ${caseLine(e.foundIn)} (${day(e.foundIn.decided)})`}</p>
          {e.smallerBench && <p className="m-0 text-warn">That bench was smaller than this one, so it may not have had the power to do this.</p>}
          <blockquote className="m-0 mt-1 text-soft">“{e.sentence}” <span className="whitespace-nowrap">({e.by && e.by.title !== e.foundIn.title ? `${caseLine(e.foundIn)}, ` : ""}{place(e)})</span></blockquote>
        </li>
      ))}</ul>
      {(later.followedBy > 0 || later.distinguishedBy > 0) && <p className="m-0 mt-1 text-soft">Followed in {later.followedBy} and distinguished in {later.distinguishedBy} later judgments.</p>}
      <p className="m-0 mt-1 text-xs text-soft">{read}. High Court judgments are not included.</p>
    </section>
  );
}

export function SourcePanel({ projectId, source, onClose }: { projectId: string; source: Source; onClose: () => void }) {
  const isFile = source.kind === "file";
  const view = useQuery<PassageView>({ queryKey: ["passage", source.kind, source.passageId], queryFn: () => isFile
    ? read(research.GET("/v1/projects/{projectId}/file-passages/{passageId}", { params: { path: { projectId, passageId: source.passageId } } }))
    : read(research.GET("/v1/passages/{passageId}", { params: { path: { passageId: source.passageId } } })), staleTime: Infinity });
  const heading = useRef<HTMLHeadingElement>(null);
  const cited = useRef<HTMLElement>(null);
  useEffect(() => { heading.current?.focus({ preventScroll: true }); }, [source.passageId]);
  // Show the cited words first. What comes before them is one scroll up.
  useEffect(() => { if (view.data) cited.current?.scrollIntoView?.({ block: "start" }); }, [view.data, source.passageId]);
  return (
    <Panel label="Source" onClose={onClose} title={<h2 ref={heading} tabIndex={-1} className="m-0 text-[15px] leading-snug font-semibold outline-none">{isFile ? source.title : caseTitle(source.title)}</h2>} top={<>
      <p className="my-1 text-[13px] text-soft">{isFile ? "Document in this matter. It shows what the document says, not what is proved." : source.citations.map(citation).join(" · ")}</p>
      {view.data && !isFile && <><p className="my-1 text-[13px] text-soft">Supreme Court · {view.data.benchSize} {view.data.benchSize === 1 ? "judge" : "judges"} · {day(view.data.decided)}</p><Later later={view.data.later} /></>}
    </>}>
      {view.isPending && <Waiting>Opening the source…</Waiting>}
      {view.error && <Problem error={view.error} retry={() => void view.refetch()} />}
      {view.data && <>
        {view.data.passages.map((p) => {
          const isCited = p.id === source.passageId;
          return <section key={p.id} ref={isCited ? cited : undefined} className={isCited ? "my-3 scroll-mt-3 border-l-2 border-act bg-side px-3 py-2" : "my-3 px-3 text-soft"}><p className="m-0 mb-1 text-xs">{isCited ? "Cited passage · " : ""}{place(p)}</p><p className="m-0 text-sm wrap-anywhere">{p.text}</p></section>;
        })}
      </>}
    </Panel>
  );
}

export function ThreadView({ project, threadId }: { project: Project; threadId: string }) {
  const queries = useQueryClient();
  const [source, setSource] = useState<Source>();
  const thread = useQuery<Thread>({ queryKey: ["thread", threadId], queryFn: () => read(research.GET("/v1/threads/{threadId}", { params: { path: { threadId } } })) });
  const threads = useThreads(project.id);
  const ask = useAsk(project.id, threadId, () => undefined);
  const refresh = () => void queries.invalidateQueries({ queryKey: ["thread", threadId] });
  const stop = useMutation({ mutationFn: (questionId: string) => read(research.POST("/v1/questions/{questionId}/stop", { params: { path: { questionId } } })), onSuccess: refresh });
  useEffect(() => setSource(undefined), [threadId]);
  const title = threads.data?.find((t) => t.id === threadId)?.title ?? thread.data?.questions[0]?.text ?? "Thread";
  const running = thread.data?.questions.some((q) => q.status === "running") ?? false;
  return (
    <div className="flex min-h-0 flex-1">
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="border-b border-line px-5 py-3 md:px-8">
          <p className="m-0 truncate"><Link to="/projects/$projectId" params={{ projectId: project.id }} className="text-soft no-underline hover:underline">{project.name}</Link> <span aria-hidden="true" className="text-soft">/</span> <span className="font-semibold">{title}</span></p>
          <p className="m-0 text-xs text-soft">{project.clientName}</p>
        </header>
        <div className="flex-1 overflow-y-auto px-5 py-6 md:px-8"><div className="mx-auto max-w-[760px]">
          {thread.isPending && <Waiting>Opening the thread…</Waiting>}
          {thread.error && <Problem error={thread.error} retry={() => void thread.refetch()} />}
          {stop.error && <Problem error={stop.error} />}
          {thread.data?.questions.map((q) => <QuestionBlock key={q.id} question={q} onSource={setSource} onEnd={refresh} onStop={() => stop.mutate(q.id)} onConfirm={() => ask.mutate({ text: q.text, confirmed: true })} />)}
        </div></div>
        {thread.data && project.role !== "viewer" && project.status === "active" && <div className="px-5 pb-5 md:px-8"><div className="mx-auto max-w-[760px]"><AskBox project={project} label="Reply in this thread" busy={ask.isPending || running} error={ask.error} onAsk={(text, lookIn) => ask.mutateAsync({ text, lookIn })} /></div></div>}
      </div>
      {source && <SourcePanel projectId={project.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

export const projectQuery = (id: string) => ({ queryKey: ["project", id], queryFn: () => read<Project>(core.GET("/v1/projects/{projectId}", { params: { path: { projectId: id } } })) });
