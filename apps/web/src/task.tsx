import { Chosen } from "./sources";
import { agents, read, type Source, type StepDetail, type Task, type TaskStep } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { caseTitle } from "./format";
import { CounterpointList } from "./counterview";
import { PartList } from "./parts";
import { OutsideResults } from "./outside";
import { PlanCard, SecondReader } from "./plan";
import { SectionNotesView } from "./sections";
import { ProposedDraftCard, ProposedReviewCard } from "./proposed";
import { ProposedTableCard } from "./tables";
import { Paragraphs, SourceButton } from "./answer";
import { Outcome, Turn } from "./thread";
import { Button, Check, ChevronRight, Circle, CircleDot, LoaderCircle, ErrorNote, TriangleAlert } from "./ui";
import { isOpen, useTask, view } from "./useTask";
import { DocumentCard } from "./writtendocuments";

/** Says something to a task at work, or answers what it asked. A retry reuses
 *  the same id, so a message cannot arrive twice. */
export function useTell(taskId: string) {
  const queries = useQueryClient();
  const attempt = useRef<{ key: string; id: string }>(undefined);
  return useMutation({
    mutationFn: async ({ text, questionId }: { text: string; questionId?: string }) => {
      const params = { path: { taskId } };
      if (questionId)
        return void (await read(agents.POST("/v1/tasks/{taskId}/replies", { params, body: { questionId, text } })));
      if (attempt.current?.key !== taskId + text) attempt.current = { key: taskId + text, id: crypto.randomUUID() };
      await read(agents.POST("/v1/tasks/{taskId}/messages", { params, body: { id: attempt.current.id, text } }));
      attempt.current = undefined;
    },
    onSuccess: () => queries.invalidateQueries({ queryKey: ["waiting"] }),
  });
}

export const took = (s: number) => (s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`);
const steps = (n: number) => `${n} ${n === 1 ? "step" : "steps"}`;

function Step({ step, onSource }: { step: TaskStep; onSource: (s: Source) => void }) {
  const [open, setOpen] = useState(false);
  const over = step.status !== "running";
  const detail = useQuery<StepDetail>({
    queryKey: ["step", step.id],
    enabled: open && over,
    staleTime: Infinity,
    queryFn: () => read(agents.GET("/v1/steps/{stepId}", { params: { path: { stepId: step.id } } })),
  });
  const icon =
    step.status === "running" ? (
      <LoaderCircle size={14} className="animate-spin motion-reduce:animate-none" aria-label="Working" />
    ) : step.status === "failed" ? (
      <TriangleAlert size={14} className="text-warn" aria-label="Didn't work" />
    ) : (
      <Check size={14} className="text-ok" aria-label="Done" />
    );
  const line = (
    <>
      <span className="mt-[3px] shrink-0">{icon}</span>
      <span className="min-w-0 flex-1 wrap-anywhere">
        {over ? step.done : `${step.now}…`}
        {step.about && <span className="ml-1">: {caseTitle(step.about)}</span>}
        {step.summary && <span className="ml-2 text-soft">{step.summary}</span>}
      </span>
    </>
  );
  if (!over) return <div className="flex gap-2 py-1">{line}</div>;
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)} className="group/step">
      <summary className="flex cursor-pointer list-none gap-2 rounded py-1 hover:bg-side [&::-webkit-details-marker]:hidden">
        {line}
        <ChevronRight size={13} aria-hidden className="mt-1 shrink-0 text-soft group-open/step:rotate-90" />
      </summary>
      <div className="mb-2 ml-[22px] border-l border-line pl-3">
        {detail.isPending && <p className="m-0 text-soft">Opening…</p>}
        {detail.error && <ErrorNote error={detail.error} retry={() => void detail.refetch()} />}
        {detail.data && (
          <>
            <p className="m-0 whitespace-pre-wrap text-soft wrap-anywhere">{detail.data.text}</p>
            {detail.data.sources.length > 0 && (
              <ul className="mt-1.5 flex list-none flex-wrap gap-1.5 p-0">
                {detail.data.sources.map((s) => (
                  <li key={s.passageId}>
                    <SourceButton s={s} onOpen={onSource} />
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </div>
    </details>
  );
}

const planIcon = {
  done: <Check size={13} className="text-ok" aria-label="Done" />,
  doing: <CircleDot size={13} aria-label="Doing now" />,
  todo: <Circle size={13} className="text-soft" aria-label="To do" />,
};

/** What onAsks says while a plan waits: it is decided on its card, not in the reply box. */
export const planToDecide = "plan";

/** A request the agent works through. Step titles come from our own code, made
 *  from the real tool call, so they cannot claim work that was not done. */
export function TaskBlock({
  matterId,
  task,
  canEdit,
  onSource,
  onConfirm,
  onEnd,
  onAsks,
  onPart,
  onCounterview,
  onDocument,
  onWrite,
}: {
  matterId: string;
  task: Task;
  canEdit: boolean;
  onSource: (s: Source) => void;
  onConfirm: () => void;
  onEnd: () => void;
  onAsks: (questionId?: string) => void;
  onPart: (partId: string) => void;
  /** Asks what the other side could argue against this answer. */
  onCounterview?: () => void;
  onDocument: (documentId: string) => void;
  /** Writes the document that was asked for without a template. */
  onWrite?: () => void;
}) {
  const queries = useQueryClient();
  const a = useTask(task, () => {
    void queries.invalidateQueries({ queryKey: ["waiting"] });
    onEnd();
  });
  const v = view(a.events);
  const open = isOpen(a.status);
  const asked = open ? v.items.findLast((x) => x.kind === "question" && x.open) : undefined;
  const plan = v.proposed.at(-1);
  const rejected = a.status === "stopped" && plan?.decision?.how === "reject";
  const planWaits = open && !!plan && !plan.decision;
  const askedId = asked?.kind === "question" ? asked.id : undefined;
  useEffect(() => {
    if (!open) return;
    onAsks(askedId ?? (planWaits ? planToDecide : undefined));
    if (askedId || planWaits) void queries.invalidateQueries({ queryKey: ["waiting"] });
    return () => onAsks(undefined);
  }, [open, askedId, planWaits]);
  const stop = useMutation({
    mutationFn: () => read(agents.POST("/v1/tasks/{taskId}/stop", { params: { path: { taskId: task.id } } })),
  });
  const tell = useTell(task.id);
  const items = (
    <div className="text-[13px]">
      {v.plan.length > 0 && (
        <ol aria-label="Plan" className="mb-2 list-none rounded border border-line p-3">
          {v.plan.map((p, i) => (
            <li key={i} className="flex items-start gap-2 py-0.5">
              <span className="mt-1">{planIcon[p.state]}</span>
              <span className={p.state === "doing" ? "font-medium" : p.state === "done" ? "text-soft" : ""}>
                {p.text}
              </span>
            </li>
          ))}
        </ol>
      )}
      {v.items.map((x) =>
        x.kind === "step" ? (
          <Step key={x.step.id} step={x.step} onSource={onSource} />
        ) : x.kind === "note" ? (
          <p key={x.number} className="my-1.5 text-soft italic">
            {x.text}
          </p>
        ) : x.kind === "question" ? (
          <p key={x.number} className="my-2 font-medium">
            {x.text}
          </p>
        ) : (
          <p
            key={x.number}
            className="my-2 ml-auto w-fit max-w-[85%] whitespace-pre-wrap rounded bg-side px-3 py-2 text-sm"
          >
            {x.text}
          </p>
        ),
      )}
      {v.items.some((x) => x.kind === "note") && (
        <p className="mt-1.5 mb-0 text-xs text-soft">
          Notes in italics are the agent's own words and were not checked against a source.
        </p>
      )}
    </div>
  );
  const heading = planWaits
    ? "Waiting for your approval"
    : a.status === "waiting"
      ? "Waiting for your answer"
      : v.reading?.state === "writing"
        ? "Writing"
        : v.reading?.state === "reading"
          ? "A second reader is checking it"
          : v.steps
            ? `Working · ${steps(v.steps)}`
            : "Getting started";
  // It looked through the firm library for a document, and proposed none.
  const untemplated =
    (a.status === "answered" || a.status === "nothing_found") &&
    v.drafts.length + v.reviews.length === 0 &&
    v.items.some((x) => x.kind === "step" && x.step.tool === "search_library");
  const shown = v.paragraphs.length + v.counterpoints.length;
  return (
    <Turn asked={task.text} chosen={<Chosen matterId={matterId} of={task} />}>
      {open && !a.lost && (
        <div className="mb-2 flex items-center justify-between gap-3 text-[13px]">
          <p className="m-0">
            <span role="status" className="font-medium">
              {heading}
            </span>
            <span className="ml-1.5 text-soft">{took(a.seconds)}</span>
          </p>
          {canEdit && (
            <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>
              {stop.isSuccess ? "Stopping…" : "Stop"}
            </Button>
          )}
        </div>
      )}
      {v.proposed.map((p) => (
        <PlanCard key={p.id} taskId={task.id} plan={p} canEdit={canEdit} open={open && p === plan} />
      ))}
      <OutsideResults all={v.outside} />
      {(stop.error ?? tell.error) && <ErrorNote error={stop.error ?? tell.error} />}
      {open
        ? items
        : v.items.length > 0 && (
            <details className="mb-3 text-[13px]">
              <summary className="cursor-pointer text-soft">
                Worked through {steps(v.steps)} in {took(a.seconds)}
              </summary>
              <div className="mt-2">{items}</div>
            </details>
          )}
      {asked?.kind === "question" && canEdit && asked.choices.length > 0 && (
        <div className="my-2 flex flex-wrap gap-2">
          {asked.choices.map((c, i) => (
            <Button
              key={c}
              quiet={i > 0}
              disabled={tell.isPending || tell.isSuccess}
              onClick={() => tell.mutate({ text: c, questionId: asked.id })}
            >
              {c}
            </Button>
          ))}
        </div>
      )}
      {v.parts.length > 0 && <PartList parts={v.parts} onOpen={onPart} />}
      {v.tables.map((t) => (
        <ProposedTableCard key={t.id} matterId={matterId} table={t} canEdit={canEdit} />
      ))}
      {v.drafts.map((d) => (
        <ProposedDraftCard key={d.id} matterId={matterId} draft={d} canEdit={canEdit} />
      ))}
      {v.reviews.map((r) => (
        <ProposedReviewCard key={r.id} matterId={matterId} review={r} canEdit={canEdit} />
      ))}
      {v.document && <DocumentCard documentId={v.document} onOpen={onDocument} />}
      {untemplated && canEdit && onWrite && (
        <div className="my-3 flex flex-wrap items-center gap-3 text-[13px] text-soft">
          No approved template or playbook was chosen for this.
          <Button quiet onClick={onWrite}>
            Write it without a template
          </Button>
        </div>
      )}
      {v.paragraphs.length > 0 && (
        <div className="mt-3">
          <Paragraphs all={v.paragraphs} onSource={onSource} />
        </div>
      )}
      <CounterpointList all={v.counterpoints} onSource={onSource} />
      {!open && <SecondReader of={v.reading} />}
      {a.status === "answered" && (
        <SectionNotesView text={[task.text, ...[...v.paragraphs, ...v.counterpoints].map((p) => p.text)].join("\n")} />
      )}
      {a.status === "answered" && canEdit && onCounterview && task.kind === "answer" && shown > 0 && (
        <Button quiet className="mb-3" onClick={onCounterview}>
          What would the other side say?
        </Button>
      )}
      <div role="status" className="text-sm text-soft">
        {a.lost && <p>The connection to this work was closed. Reload the page to check your access.</p>}
        {a.status === "working" && !a.lost && v.reading?.state === "reading" && (
          <p>
            Another model reads the whole {task.kind === "document" ? "document" : "answer"} against the papers before
            you see it…
          </p>
        )}
        {a.problem ? (
          <p>{a.problem}</p>
        ) : (
          <Outcome status={rejected ? "rejected" : a.status} removed={open ? 0 : a.removed} onConfirm={onConfirm} />
        )}
      </div>
    </Turn>
  );
}
