import {
  agents,
  core,
  type Judgment,
  type LaterTreatment,
  type LookIn,
  type PassageView,
  type Matter,
  type Question,
  read,
  research,
  type Source,
  type Thread,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type KeyboardEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { canEdit, useTasks, useThreads } from "./data";
import { caseTitle, citation, day, laterLabel, place } from "./format";
import { AskNext, Confidence, CopyAnswer, HowItGotThere, Paragraphs, PickWords } from "./answer";
import { ActPanel } from "./act";
import { SectionNotesView } from "./sections";
import { AttachFiles } from "./files";
import { PartPanel, partsDone } from "./parts";
import { TaskBlock, useTell } from "./task";
import { view } from "./useTask";
import { Button, Label, Mark, Panel, ErrorNote, Send, TriangleAlert, Waiting } from "./ui";
import { RecordLink } from "./records";
import { useAnswer } from "./useAnswer";

type Asked = { text: string; confirmed?: boolean; lookIn?: LookIn; work?: boolean };

const places: Record<LookIn, string> = { both: "Case files and law", files: "Case files only", law: "Law only" };

/** Asks in a thread, or starts one. "work" hands it to the agent, which chooses
 *  its own steps; otherwise it is a quick answer. A retry after a failure
 *  reuses the same id, so nothing can be asked twice. */
export function useAsk(matterId: string, threadId: string | undefined, done: (threadId: string) => void) {
  const queries = useQueryClient();
  const attempt = useRef<{ key: string; id: string }>(undefined);
  return useMutation({
    mutationFn: async ({
      text,
      confirmed = false,
      lookIn = "both",
      work = false,
    }: Asked): Promise<{ threadId: string }> => {
      const key = JSON.stringify([matterId, threadId, text, confirmed, lookIn, work]);
      if (attempt.current?.key !== key) attempt.current = { key, id: crypto.randomUUID() };
      if (work)
        return read(
          agents.POST("/v1/matters/{matterId}/tasks", {
            params: { path: { matterId } },
            body: { id: attempt.current.id, threadId, text, confirmed },
          }),
        );
      return read(
        research.POST("/v1/matters/{matterId}/questions", {
          params: { path: { matterId } },
          body: { id: attempt.current.id, threadId, text, confirmed, lookIn },
        }),
      );
    },
    onSuccess: async (r) => {
      attempt.current = undefined;
      await Promise.all([
        queries.invalidateQueries({ queryKey: ["thread", r.threadId] }),
        queries.invalidateQueries({ queryKey: ["tasks", r.threadId] }),
        queries.invalidateQueries({ queryKey: ["threads", matterId] }),
      ]);
      done(r.threadId);
    },
  });
}

/** The reply box. With a matter it also takes files, which go to Files.
 *  "plain" is for words to an agent that is already at work. */
export function AskBox({
  label,
  onAsk,
  busy,
  error,
  matter,
  plain,
  start = "",
  add,
}: {
  start?: string;
  /** Words to put in the box, after what is there. A new number puts them in again. */
  add?: { n: number; text: string };
  label: string;
  onAsk: (text: string, lookIn: LookIn, work: boolean) => Promise<unknown>;
  busy: boolean;
  error: unknown;
  matter?: Matter;
  plain?: boolean;
}) {
  const [text, setText] = useState(start);
  const [lookIn, setLookIn] = useState<LookIn>("both");
  const [work, setWork] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const put = useRef(0);
  useEffect(() => {
    if (!add || put.current === add.n) return;
    put.current = add.n;
    setText((t) => (t.trim() ? `${t.trimEnd()}\n${add.text}` : add.text).slice(0, 2000));
    area.current?.focus();
  }, [add]);
  const send = async (e?: FormEvent) => {
    e?.preventDefault();
    if (!text.trim() || busy) return;
    try {
      await onAsk(text.trim(), lookIn, work);
      setText("");
    } catch {
      /* shown below; the text is kept */
    }
  };
  const keys = (e: KeyboardEvent) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void send();
    }
  };
  return (
    <form onSubmit={send}>
      {error ? <ErrorNote error={error} /> : null}
      <div className="rounded border border-line bg-page p-3 focus-within:border-soft">
        <textarea
          ref={area}
          aria-label={label}
          placeholder={`${label}…`}
          rows={2}
          maxLength={2000}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={keys}
          className="block w-full resize-none bg-transparent outline-none placeholder:text-soft"
        />
        <div className="mt-2 flex items-end justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            {matter && <AttachFiles matterId={matter.id} />}
            {!plain && (
              <label className="text-[13px] text-soft">
                <span className="sr-only">How to answer</span>
                <select
                  value={work ? "work" : "quick"}
                  onChange={(e) => setWork(e.target.value === "work")}
                  className="rounded border border-line bg-page px-1.5 py-1.5 text-ink"
                >
                  <option value="quick">Quick answer</option>
                  <option value="work">Work through it</option>
                </select>
              </label>
            )}
            {!plain && !work && (
              <label className="text-[13px] text-soft">
                Look in{" "}
                <select
                  value={lookIn}
                  onChange={(e) => setLookIn(e.target.value as LookIn)}
                  className="rounded border border-line bg-page px-1.5 py-1.5 text-ink"
                >
                  {(Object.keys(places) as LookIn[]).map((p) => (
                    <option key={p} value={p}>
                      {places[p]}
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>
          <Send disabled={busy || !text.trim()} />
        </div>
      </div>
    </form>
  );
}

/** What was asked, on the right, and the reply beside our mark. */
export function Turn({ asked, children }: { asked: string; children: ReactNode }) {
  return (
    <article className="mb-8">
      <h2 className="mb-4 ml-auto w-fit max-w-[85%] whitespace-pre-wrap rounded bg-side px-4 py-3 text-sm font-normal">
        {asked}
      </h2>
      <div className="flex gap-3">
        <span className="mt-0.5">
          <Mark />
        </span>
        <div className="min-w-0 flex-1">{children}</div>
      </div>
    </article>
  );
}

/** How an answer ended, in the same words for a quick answer and for an agent. */
export function Outcome({ status, removed, onConfirm }: { status: string; removed: number; onConfirm: () => void }) {
  return (
    <>
      {status === "nothing_found" && (
        <p>No answer that we could support with a source. Try naming the Act, the section or the key facts.</p>
      )}
      {status === "refused" && (
        <p>This isn't something legalAI does. It helps with legal research, case files, drafting and contracts.</p>
      )}
      {status === "needs_confirmation" && (
        <div className="flex flex-wrap items-center gap-3">
          <span>Is this question for your matter?</span>
          <Button onClick={onConfirm}>Yes, it's for my matter</Button>
        </div>
      )}
      {status === "stopped" && <p>Stopped. Anything shown above was already checked.</p>}
      {status === "failed" && (
        <p>The answer couldn't be finished. Anything shown above was already checked. Ask again to retry.</p>
      )}
      {removed > 0 && (
        <p className="mt-1">
          {removed} {removed === 1 ? "point" : "points"} removed: no supporting source found.
        </p>
      )}
    </>
  );
}

export function QuestionBlock({
  question,
  onSource,
  onConfirm,
  onEnd,
  onStop,
  onPick,
  next,
}: {
  question: Question;
  onSource: (s: Source) => void;
  onConfirm: () => void;
  onEnd: () => void;
  onStop: () => void;
  /** Puts words in the reply box. Left out for someone who can only read. */
  onPick?: (text: string) => void;
  /** The questions to go on with, under the last answer only. */
  next?: ReactNode;
}) {
  const a = useAnswer(question, onEnd);
  return (
    <Turn asked={question.text}>
      {onPick ? (
        <PickWords onPick={onPick}>
          <Paragraphs all={a.paragraphs} onSource={onSource} />
        </PickWords>
      ) : (
        <Paragraphs all={a.paragraphs} onSource={onSource} />
      )}
      <div role="status" className="text-sm text-soft">
        {a.lost && <p>The connection to this answer was closed. Reload the page to check your access.</p>}
        {!a.lost && a.status === "running" && (
          <div className="flex items-center gap-3">
            <span>
              {a.paragraphs.length
                ? "Checking the next point against its source…"
                : "Reading judgments and checking sources…"}
            </span>
            <Button quiet onClick={onStop}>
              Stop
            </Button>
          </div>
        )}
        <Outcome status={a.status} removed={a.removed} onConfirm={onConfirm} />
        {a.status === "answered" && (
          <SectionNotesView text={[question.text, ...a.paragraphs.map((p) => p.text)].join("\n")} />
        )}
        {a.keywordOnly && (
          <p className="mt-1">Only exact words were searched this time, so some cases may be missing.</p>
        )}
      </div>
      {question.status !== "running" && question.paragraphs.length > 0 && (
        <div className="mt-3 flex flex-wrap items-start gap-x-5 gap-y-2">
          {question.confidence && <Confidence of={question.confidence} />}
          <HowItGotThere q={question} onSource={onSource} />
          <CopyAnswer q={question} />
        </div>
      )}
      {next}
    </Turn>
  );
}

const caseLine = (j: Judgment) => `${caseTitle(j.title)}, ${citation(j.citations[0] ?? "")}`;

/** What later judgments did to this one. It never says a judgment is good law,
 *  only what was found and how much was read. */
export function Later({ later }: { later: LaterTreatment | undefined }) {
  if (!later || later.judgmentsChecked === 0)
    return (
      <p className="mt-2">
        <Label look="warn">Later treatment not checked</Label>
      </p>
    );
  const read = `${later.judgmentsChecked.toLocaleString("en-IN")} Supreme Court judgments read, up to ${day(later.checkedUntil)}`;
  return (
    <section aria-label="Later treatment" className="mt-2 text-sm">
      {later.events.length === 0 && <p className="m-0">No negative treatment found in our library.</p>}
      <ul className="m-0 max-h-[38vh] list-none overflow-y-auto p-0">
        {later.events.map((e) => (
          <li key={e.passageId + e.kind + (e.by?.title ?? "")} className="mb-2 rounded bg-warn-bg px-3 py-2">
            <p className="m-0 flex items-center gap-1.5 font-medium text-warn">
              <TriangleAlert size={13} aria-hidden />
              {laterLabel(e.kind, e.confirmed)}
            </p>
            <p className="m-0">
              {e.by
                ? `By ${caseLine(e.by)} (${day(e.by.decided)})`
                : `Noted in ${caseLine(e.foundIn)} (${day(e.foundIn.decided)})`}
            </p>
            {e.smallerBench && (
              <p className="m-0 text-warn">
                That bench was smaller than this one, so it may not have had the power to do this.
              </p>
            )}
            <blockquote className="m-0 mt-1 text-soft">
              “{e.sentence}”{" "}
              <span className="whitespace-nowrap">
                ({e.by && e.by.title !== e.foundIn.title ? `${caseLine(e.foundIn)}, ` : ""}
                {place(e)})
              </span>
            </blockquote>
          </li>
        ))}
      </ul>
      {(later.followedBy > 0 || later.distinguishedBy > 0) && (
        <p className="m-0 mt-1 text-soft">
          Followed in {later.followedBy} and distinguished in {later.distinguishedBy} later judgments.
        </p>
      )}
      <p className="m-0 mt-1 text-xs text-soft">{read}. High Court judgments are not included.</p>
    </section>
  );
}

export function SourcePanel(p: { matterId: string; source: Source; onClose: () => void }) {
  return p.source.kind === "act" ? <ActPanel source={p.source} onClose={p.onClose} /> : <PassagePanel {...p} />;
}

function PassagePanel({ matterId, source, onClose }: { matterId: string; source: Source; onClose: () => void }) {
  const isFile = source.kind === "file";
  const view = useQuery<PassageView>({
    // A file can be erased or its matter closed to this person, so its passages are
    // asked for each time and kept per matter. Public law does not change.
    queryKey: isFile
      ? ["passage", source.kind, matterId, source.passageId]
      : ["passage", source.kind, source.passageId],
    queryFn: () =>
      isFile
        ? read(
            research.GET("/v1/matters/{matterId}/file-passages/{passageId}", {
              params: { path: { matterId, passageId: source.passageId } },
            }),
          )
        : read(research.GET("/v1/passages/{passageId}", { params: { path: { passageId: source.passageId } } })),
    staleTime: isFile ? 0 : Infinity,
    gcTime: isFile ? 0 : undefined,
  });
  const heading = useRef<HTMLHeadingElement>(null);
  const cited = useRef<HTMLElement>(null);
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, [source.passageId]);
  // Show the cited words first. What comes before them is one scroll up.
  useEffect(() => {
    if (view.data) cited.current?.scrollIntoView?.({ block: "start" });
  }, [view.data, source.passageId]);
  return (
    <Panel
      label="Source"
      onClose={onClose}
      title={
        <h2 ref={heading} tabIndex={-1} className="m-0 text-[15px] leading-snug font-semibold outline-none">
          {isFile ? source.title : caseTitle(source.title)}
        </h2>
      }
      top={
        <>
          <p className="my-1 text-[13px] text-soft">
            {isFile
              ? "File in this matter. It shows what the file says, not what is proved."
              : source.citations.map(citation).join(" · ")}
          </p>
          {isFile && (
            <p className="my-1 text-[13px]">
              <Link
                to="/matters/$matterId/file"
                params={{ matterId }}
                search={{ passage: source.passageId }}
                className="text-ink"
              >
                Open the file at {place(source)}
              </Link>
            </p>
          )}
          {view.data && !isFile && (
            <>
              <p className="my-1 text-[13px] text-soft">
                Supreme Court · {view.data.benchSize} {view.data.benchSize === 1 ? "judge" : "judges"} ·{" "}
                {day(view.data.decided)}
              </p>
              <Later later={view.data.later} />
            </>
          )}
        </>
      }
    >
      {view.isPending && <Waiting>Opening the source…</Waiting>}
      {view.error && <ErrorNote error={view.error} retry={() => void view.refetch()} />}
      {view.data &&
        view.data.passages.map((p) => {
          const isCited = p.id === source.passageId;
          return (
            <section
              key={p.id}
              ref={isCited ? cited : undefined}
              className={isCited ? "my-3 scroll-mt-3 border-l-2 border-act bg-side px-3 py-2" : "my-3 px-3 text-soft"}
            >
              <p className="m-0 mb-1 text-xs">
                {isCited ? "Cited passage · " : ""}
                {place(p)}
              </p>
              <p className="m-0 text-sm wrap-anywhere">{p.text}</p>
            </section>
          );
        })}
    </Panel>
  );
}

export function ThreadView({ matter, threadId }: { matter: Matter; threadId: string }) {
  const queries = useQueryClient();
  const [source, setSource] = useState<Source>();
  const [part, setPart] = useState<string>(); // an open part, or "all" for the list
  const thread = useQuery<Thread>({
    queryKey: ["thread", threadId],
    queryFn: () => read(research.GET("/v1/threads/{threadId}", { params: { path: { threadId } } })),
  });
  const threads = useThreads(matter.id);
  const ask = useAsk(matter.id, threadId, () => undefined);
  const tasks = useTasks(matter.id, threadId);
  const refresh = () =>
    void Promise.all(["thread", "tasks"].map((k) => queries.invalidateQueries({ queryKey: [k, threadId] })));
  const stop = useMutation({
    mutationFn: (questionId: string) =>
      read(research.POST("/v1/questions/{questionId}/stop", { params: { path: { questionId } } })),
    onSuccess: refresh,
  });
  useEffect(() => {
    setSource(undefined);
    setPart(undefined);
    setAdded(undefined);
  }, [threadId]);
  const title = threads.data?.find((t) => t.id === threadId)?.title ?? thread.data?.title ?? "Thread";
  const running = thread.data?.questions.some((q) => q.status === "running") ?? false;
  const [added, setAdded] = useState<{ n: number; text: string }>();
  const pick = (text: string) => setAdded((was) => ({ n: (was?.n ?? 0) + 1, text }));
  const active = tasks.data?.find((x) => x.status === "working" || x.status === "waiting");
  // The agent says when it asks something or goes on, before the list is read again.
  const [asks, setAsks] = useState<string>();
  const tell = useTell(active?.id ?? "");
  const parts = tasks.data?.flatMap((x) => view(x.events).parts) ?? [];
  const openPart = (id: string) => {
    setSource(undefined);
    setPart(id);
  };
  const turns = [
    ...(thread.data?.questions.map((q) => ({ at: q.askedAt, q, task: undefined })) ?? []),
    ...(tasks.data?.map((task) => ({ at: task.createdAt, q: undefined, task })) ?? []),
  ].sort((a, b) => a.at.localeCompare(b.at));
  return (
    <div className="flex min-h-0 flex-1">
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center justify-between gap-4 border-b border-line px-5 py-3 md:px-8">
          <div className="min-w-0">
            <p className="m-0 truncate">
              <Link
                to="/matters/$matterId"
                params={{ matterId: matter.id }}
                className="text-soft no-underline hover:underline"
              >
                {matter.name}
              </Link>{" "}
              <span aria-hidden="true" className="text-soft">
                /
              </span>{" "}
              <span className="font-semibold">{title}</span>
            </p>
            <p className="m-0 text-xs text-soft">
              {matter.clientName}
              {parts.length > 0 && ` · ${partsDone(parts)}`}
            </p>
          </div>
          {parts.length > 0 && (
            <Button quiet className="shrink-0" onClick={() => openPart("all")}>
              Parts of this work · {parts.length}
            </Button>
          )}
        </header>
        <div className="flex-1 overflow-y-auto px-5 py-6 md:px-8">
          <div className="mx-auto max-w-[760px]">
            {thread.isPending && <Waiting>Opening the thread…</Waiting>}
            {thread.error && <ErrorNote error={thread.error} retry={() => void thread.refetch()} />}
            {stop.error && <ErrorNote error={stop.error} />}
            {tasks.error && <ErrorNote error={tasks.error} retry={() => void tasks.refetch()} />}
            {turns.map(({ q, task }) =>
              q ? (
                <div key={q.id}>
                  <QuestionBlock
                    question={q}
                    onSource={setSource}
                    onEnd={refresh}
                    onStop={() => stop.mutate(q.id)}
                    onConfirm={() => ask.mutate({ text: q.text, confirmed: true })}
                    onPick={canEdit(matter) ? pick : undefined}
                    next={
                      canEdit(matter) && q === turns.at(-1)?.q && q.status === "answered" ? (
                        <AskNext
                          all={q.askNext}
                          busy={ask.isPending}
                          onAsk={(text) => ask.mutate({ text, lookIn: q.lookIn })}
                        />
                      ) : null
                    }
                  />
                  {q.status !== "running" && (
                    <div className="-mt-3 mb-6 pl-8">
                      <RecordLink matter={matter} work={`question:${q.id}`} />
                    </div>
                  )}
                </div>
              ) : (
                <div key={task.id}>
                  <TaskBlock
                    matterId={matter.id}
                    task={task}
                    canEdit={canEdit(matter)}
                    onSource={setSource}
                    onEnd={refresh}
                    onAsks={setAsks}
                    onPart={openPart}
                    onConfirm={() => ask.mutate({ text: task.text, confirmed: true, work: true })}
                  />
                  {task.status !== "working" && task.status !== "waiting" && (
                    <div className="-mt-3 mb-6 pl-8">
                      <RecordLink matter={matter} work={`task:${task.id}`} />
                    </div>
                  )}
                </div>
              ),
            )}
          </div>
        </div>
        {thread.data && canEdit(matter) && (
          <div className="px-5 pb-5 md:px-8">
            <div className="mx-auto max-w-[760px]">
              {active ? (
                <AskBox
                  key="tell"
                  add={added}
                  plain
                  matter={matter}
                  label={asks ? "Answer the question above" : "Add something while it works"}
                  busy={tell.isPending}
                  error={tell.error}
                  onAsk={(text) => tell.mutateAsync({ text, questionId: asks }).then(() => setAdded(undefined))}
                />
              ) : (
                <AskBox
                  key="ask"
                  add={added}
                  matter={matter}
                  label="Reply in this thread"
                  busy={ask.isPending || running}
                  error={ask.error}
                  onAsk={(text, lookIn, work) =>
                    ask.mutateAsync({ text, lookIn, work }).then(() => setAdded(undefined))
                  }
                />
              )}
            </div>
          </div>
        )}
      </div>
      {source ? (
        <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />
      ) : (
        part && (
          <PartPanel
            open={part}
            parts={parts}
            canEdit={canEdit(matter)}
            onOpen={setPart}
            onSource={setSource}
            onClose={() => setPart(undefined)}
            onChanged={refresh}
          />
        )
      )}
    </div>
  );
}

export const matterQuery = (id: string) => ({
  queryKey: ["matter", id],
  queryFn: () => read<Matter>(core.GET("/v1/matters/{matterId}", { params: { path: { matterId: id } } })),
});
