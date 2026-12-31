import {
  core,
  type Judgment,
  type LaterTreatment,
  type PassageView,
  type Matter,
  type Question,
  read,
  research,
  type Source,
  type Thread,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate } from "@tanstack/react-router";
import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { canEdit, useMe, useTasks, useThreads } from "./data";
import { caseTitle, citation, day, laterLabel, place } from "./format";
import { AskNext, Confidence, CopyAnswer, HowItGotThere, Paragraphs, PickWords } from "./answer";
import { ActPanel } from "./act";
import { SectionNotesView } from "./sections";
import { AskBox, sameAs, useAsk } from "./ask";
import { Chosen } from "./sources";
import { MatterName } from "./twomatters";
import { PartPanel, partsDone } from "./parts";
import { planToDecide, TaskBlock, useTell } from "./task";
import { view } from "./useTask";
import { FactsFromAnswer, SoFar, ThreadFacts } from "./savedfacts";
import { Button, Label, Mark, Panel, ErrorNote, TriangleAlert, Waiting } from "./ui";
import { RecordLink } from "./records";
import { PinButton, ThreadDetails } from "./mythreads";
import { useAnswer } from "./useAnswer";
import { WrittenDocumentView } from "./writtendocuments";

/** What was asked, on the right, and the reply beside our mark. */
export function Turn({ asked, chosen, children }: { asked: string; chosen?: ReactNode; children: ReactNode }) {
  return (
    <article className="mb-8">
      <h2 className="mb-4 ml-auto w-fit max-w-[85%] whitespace-pre-wrap rounded bg-side px-4 py-3 text-sm font-normal">
        {asked}
      </h2>
      {chosen}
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
export function Outcome({
  status,
  removed,
  onConfirm,
  law,
}: {
  status: string;
  removed: number;
  /** Left out for someone who can't ask here. */
  onConfirm?: () => void;
  /** Asked without a matter. */
  law?: boolean;
}) {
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
          {onConfirm ? (
            <>
              <span>Is this question for your {law ? "legal work" : "matter"}?</span>
              <Button onClick={onConfirm}>Yes, it's for my {law ? "work" : "matter"}</Button>
            </>
          ) : (
            <span>Not answered. legalAI asked whether this question is for the matter.</span>
          )}
        </div>
      )}
      {status === "rejected" && <p>You rejected the plan, so nothing was done.</p>}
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
  onDeeper,
  next,
  matterId,
}: {
  question: Question;
  /** Asks again with a full search. Left out for someone who can only read. */
  onDeeper?: () => void;
  matterId?: string;
  onSource: (s: Source) => void;
  /** Left out for someone who can't ask here. */
  onConfirm?: () => void;
  onEnd: () => void;
  onStop: () => void;
  /** Puts words in the reply box. Left out for someone who can only read. */
  onPick?: (text: string) => void;
  /** The questions to go on with, under the last answer only. */
  next?: ReactNode;
}) {
  const a = useAnswer(question, onEnd);
  return (
    <Turn asked={question.text} chosen={matterId && <Chosen matterId={matterId} of={question} />}>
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
        <Outcome status={a.status} removed={a.removed} onConfirm={onConfirm} law={!matterId} />
        {a.status === "answered" && (
          <SectionNotesView text={[question.text, ...a.paragraphs.map((p) => p.text)].join("\n")} />
        )}
        {a.keywordOnly && (
          <p className="mt-1">Only exact words were searched this time, so some cases may be missing.</p>
        )}
      </div>
      {question.fromFacts && (
        <p className="m-0 mt-3 flex items-center gap-2 text-[13px] text-soft">
          Answered from the case facts.
          {onDeeper && (
            <Button quiet onClick={onDeeper}>
              Look deeper
            </Button>
          )}
        </p>
      )}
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

export function SourcePanel(p: { matterId?: string; source: Source; onClose: () => void }) {
  return p.source.kind === "act" ? <ActPanel source={p.source} onClose={p.onClose} /> : <PassagePanel {...p} />;
}

function PassagePanel(p: { matterId?: string; source: Source; onClose: () => void }) {
  const { source, onClose } = p;
  const matterId = source.matterId ?? p.matterId ?? ""; // a thread can read a second matter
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
            {isFile ? (
              <>
                File in {source.matterId ? <MatterName id={source.matterId} /> : "this matter"}. It shows what the file
                says, not what is proved.
              </>
            ) : (
              source.citations.map(citation).join(" · ")
            )}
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
  const [details, setDetails] = useState(false);
  const [document, setDocument] = useState<string>();
  const [nextDocument, setNextDocument] = useState<string>(); // waits until the open one can be left
  const thread = useQuery<Thread>({
    queryKey: ["thread", threadId],
    queryFn: () => read(research.GET("/v1/threads/{threadId}", { params: { path: { threadId } } })),
  });
  const threads = useThreads(matter.id);
  const me = useMe();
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
    setDetails(false);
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
    setDetails(false);
    setPart(id);
  };
  // Both keep their identity: the document runs them from effects.
  const bringForward = useCallback(() => {
    setDetails(false);
    setSource(undefined);
    setPart(undefined);
  }, []);
  const closeDocument = useCallback(() => {
    setDocument(nextDocument);
    setNextDocument(undefined);
  }, [nextDocument]);
  const openDocument = (id: string) => {
    setDetails(false);
    setSource(undefined);
    setPart(undefined);
    if (document && document !== id) setNextDocument(id);
    else setDocument(id);
  };
  const turns = [
    ...(thread.data?.questions.map((q) => ({ at: q.askedAt, q, task: undefined })) ?? []),
    ...(tasks.data?.map((task) => ({ at: task.createdAt, q: undefined, task })) ?? []),
  ].sort((a, b) => a.at.localeCompare(b.at));
  const second = thread.data?.secondMatterId;
  const closed = !!second && me.isSuccess && !me.data.twoMatters; // the firm turned it off again
  const mayAsk = canEdit(matter) && !(second && !me.data?.twoMatters);
  // An address can name the wrong matter, and the header would then too.
  if (thread.data && thread.data.matterId !== matter.id) {
    const matterId = thread.data.matterId;
    return matterId ? (
      <Navigate to="/matters/$matterId/threads/$threadId" params={{ matterId, threadId }} replace />
    ) : (
      <Navigate to="/threads/$threadId" params={{ threadId }} replace />
    );
  }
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
              {second && (
                <>
                  {" · Also reads "}
                  <Link to="/matters/$matterId" params={{ matterId: second }} className="text-soft">
                    <MatterName id={second} />
                  </Link>
                  . Only people who can open both see this.
                </>
              )}
              {parts.length > 0 && ` · ${partsDone(parts)}`}
            </p>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {thread.data && <PinButton threadId={threadId} title={title} pinned={thread.data.pinned} />}
            <Button
              quiet
              aria-expanded={details}
              onClick={() => {
                setSource(undefined);
                setPart(undefined);
                setDetails(!details);
              }}
            >
              Details
            </Button>
            {parts.length > 0 && (
              <Button quiet onClick={() => openPart("all")}>
                Parts<span className="max-md:sr-only"> of this work</span> · {parts.length}
              </Button>
            )}
          </div>
        </header>
        <div className="flex-1 overflow-y-auto px-5 py-6 md:px-8">
          <div className="mx-auto max-w-[760px]">
            {thread.isPending && <Waiting>Opening the thread…</Waiting>}
            {thread.error && <ErrorNote error={thread.error} retry={() => void thread.refetch()} />}
            {stop.error && <ErrorNote error={stop.error} />}
            {tasks.error && <ErrorNote error={tasks.error} retry={() => void tasks.refetch()} />}
            <SoFar turns={turns} />
            <ThreadFacts matterId={matter.id} threadId={threadId} named={!!second} />
            {second && <ThreadFacts matterId={second} threadId={threadId} named />}
            {turns.map(({ q, task }) =>
              q ? (
                <div key={q.id}>
                  <QuestionBlock
                    matterId={matter.id}
                    question={q}
                    onSource={setSource}
                    onEnd={refresh}
                    onStop={() => stop.mutate(q.id)}
                    onConfirm={
                      mayAsk ? () => ask.mutate({ ...sameAs(q, second), text: q.text, confirmed: true }) : undefined
                    }
                    onPick={mayAsk ? pick : undefined}
                    onDeeper={
                      mayAsk && !running && !ask.isPending
                        ? () => ask.mutate({ ...sameAs(q, second), text: q.text, confirmed: true, lookDeeper: true })
                        : undefined
                    }
                    next={
                      mayAsk && q.status === "answered" ? (
                        <>
                          {!q.secondMatterId && <FactsFromAnswer matter={matter} question={q} />}
                          {q === turns.at(-1)?.q && (
                            <AskNext
                              all={q.askNext}
                              busy={ask.isPending}
                              onAsk={(text) => ask.mutate({ ...sameAs(q, second), skillId: undefined, text })}
                            />
                          )}
                        </>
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
                    onDocument={openDocument}
                    onWrite={
                      active || running || ask.isPending
                        ? undefined
                        : () =>
                            ask.mutate({
                              ...sameAs(task),
                              text: task.text,
                              confirmed: true,
                              work: true,
                              kind: "document",
                              planFirst: false,
                            })
                    }
                    onConfirm={() => ask.mutate({ ...sameAs(task), text: task.text, confirmed: true, work: true })}
                    onCounterview={
                      active || running || ask.isPending
                        ? undefined
                        : () =>
                            ask.mutate({
                              ...sameAs(task),
                              skillId: undefined, // it says how to write the answer, not the other side's case
                              text: `Counterview: ${task.text}`.slice(0, 2000),
                              confirmed: true,
                              work: true,
                              kind: "counterview",
                              planFirst: false,
                            })
                    }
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
        {thread.data && closed && canEdit(matter) && (
          <div className="px-5 pb-5 md:px-8">
            <p className="mx-auto my-0 max-w-[760px] rounded border border-line bg-side p-3 text-[13px] text-soft">
              This thread reads two matters, and your firm no longer allows that. You can still read it. To ask
              something new, start a thread in one of the matters.
            </p>
          </div>
        )}
        {thread.data && mayAsk && (
          <div className="px-5 pb-5 md:px-8">
            <div className="mx-auto max-w-[760px]">
              {active && asks === planToDecide ? (
                <p className="m-0 rounded border border-line bg-side p-3 text-[13px] text-soft">
                  Decide about the plan above. Nothing starts before you do.
                </p>
              ) : active ? (
                <AskBox
                  key="tell"
                  add={added}
                  plain
                  matter={matter}
                  label={asks ? "Answer the question above" : "Add something while it works"}
                  busy={tell.isPending}
                  error={tell.error}
                  onAsk={({ text }) => tell.mutateAsync({ text, questionId: asks }).then(() => setAdded(undefined))}
                />
              ) : (
                <AskBox
                  key="ask"
                  second={second}
                  mayAdd={thread.data.mayAddMatter && tasks.data?.length === 0}
                  threadId={threadId}
                  add={added}
                  matter={matter}
                  label="Reply in this thread"
                  busy={ask.isPending || running}
                  error={ask.error}
                  onAsk={(asked) => ask.mutateAsync(asked).then(() => setAdded(undefined))}
                />
              )}
            </div>
          </div>
        )}
      </div>
      {source ? (
        <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />
      ) : details ? (
        <ThreadDetails asked={turns} matterId={matter.id} onSource={setSource} onClose={() => setDetails(false)} />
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
      {document && (
        <div className={source || part || details ? "hidden" : "contents"}>
          <WrittenDocumentView
            key={document}
            as="panel"
            matter={matter}
            documentId={document}
            next={nextDocument}
            onStay={() => setNextDocument(undefined)}
            onAsks={bringForward}
            onClose={closeDocument}
          />
        </div>
      )}
    </div>
  );
}

export const matterQuery = (id: string) => ({
  queryKey: ["matter", id],
  queryFn: () => read<Matter>(core.GET("/v1/matters/{matterId}", { params: { path: { matterId: id } } })),
});
