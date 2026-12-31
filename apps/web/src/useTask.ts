import type {
  Counterpoint,
  OutsideSearch,
  PlanDecision,
  ProposedDraft,
  ProposedPlan,
  ProposedReview,
  ProposedTable,
  SecondReading,
  Source,
  Task,
  TaskEnding,
  TaskEvent,
  TaskPart,
  TaskStep,
} from "@legalai/api-client";
import { follow, numbered } from "./stream";
import { useEffect, useRef, useState } from "react";

type Item = { number: number } & (
  | { kind: "step"; step: TaskStep }
  | { kind: "note" | "message" | "reply"; text: string }
  | { kind: "question"; id: string; text: string; choices: string[]; open: boolean }
);
export type View = {
  items: Item[];
  plan: { text: string; state: "todo" | "doing" | "done" }[];
  paragraphs: { number: number; text: string; sources: Source[]; warning?: string }[];
  counterpoints: (View["paragraphs"][number] & { counterpoint: Counterpoint })[];
  /** Every plan shown, each with what was decided about it. The last may still wait. */
  proposed: (ProposedPlan & { decision?: PlanDecision })[];
  /** What became of each search the lawyer sent outside the firm. */
  outside: OutsideSearch[];
  reading?: SecondReading;
  steps: number;
  parts: TaskPart[];
  tables: ProposedTable[];
  drafts: ProposedDraft[];
  reviews: ProposedReview[];
  /** The document it wrote, by its ID. Its words are only for who may open it. */
  document?: string;
};

/** Puts events in the order they happened. A step comes twice, when it starts
 *  and when it ends, and stays where it started. */
export function view(events: TaskEvent[]): View {
  const items: Item[] = [],
    paragraphs: View["paragraphs"] = [];
  const parts = new Map<string, TaskPart>(); // keeps the order they were made in
  let plan: View["plan"] = [];
  let reading: SecondReading | undefined;
  let document: string | undefined;
  const counterpoints: View["counterpoints"] = [],
    proposed: View["proposed"] = [],
    outside: OutsideSearch[] = [];
  const tables: ProposedTable[] = [],
    drafts: ProposedDraft[] = [],
    reviews: ProposedReview[] = [];
  for (const e of [...events].sort((a, b) => a.number - b.number)) {
    if (e.kind === "step" && e.step) {
      const step = e.step,
        at = items.findIndex((x) => x.kind === "step" && x.step.id === step.id);
      if (at < 0) items.push({ number: e.number, kind: "step", step });
      else items[at] = { number: items[at]!.number, kind: "step", step };
    } else if (e.kind === "plan" && e.plan) plan = e.plan;
    else if (e.kind === "proposed_plan" && e.proposedPlan) proposed.push({ ...e.proposedPlan });
    else if (e.kind === "plan_decision" && e.planDecision) {
      const last = proposed.at(-1);
      if (last) last.decision = e.planDecision;
    } else if (e.kind === "second_reading" && e.secondReading) reading = e.secondReading;
    else if (e.kind === "counterpoint" && e.text && e.sources && e.counterpoint)
      counterpoints.push({
        number: e.number,
        text: e.text,
        sources: e.sources,
        warning: e.warning,
        counterpoint: e.counterpoint,
      });
    else if (e.kind === "table" && e.table) tables.push(e.table);
    else if (e.kind === "draft" && e.draft) drafts.push(e.draft);
    else if (e.kind === "contract" && e.contract) reviews.push(e.contract);
    else if (e.kind === "written_document" && e.writtenDocument) document = e.writtenDocument.id;
    else if (e.kind === "outside_search" && e.outsideSearch) outside.push(e.outsideSearch);
    else if (e.kind === "part" && e.part) parts.set(e.part.id, e.part);
    else if (e.kind === "question" && e.question)
      items.push({ number: e.number, kind: "question", ...e.question, open: true });
    else if (e.kind === "paragraph" && e.text && e.sources)
      paragraphs.push({ number: e.number, text: e.text, sources: e.sources, warning: e.warning });
    else if ((e.kind === "note" || e.kind === "message" || e.kind === "reply") && e.text) {
      const asked = e.kind === "reply" ? items.findLast((x) => x.kind === "question" && x.open) : undefined;
      if (asked?.kind === "question") asked.open = false;
      items.push({ number: e.number, kind: e.kind, text: e.text });
    }
  }
  return {
    items,
    plan,
    paragraphs,
    counterpoints,
    proposed,
    outside,
    reading,
    steps: items.filter((x) => x.kind === "step").length,
    parts: [...parts.values()],
    tables,
    drafts,
    reviews,
    document,
  };
}

export type Live = {
  events: TaskEvent[];
  status: Task["status"];
  problem: string;
  removed: number;
  seconds: number;
  lost: boolean;
};
const saved = (t: Task): Live => ({
  events: t.events,
  status: t.status,
  problem: t.problem,
  removed: t.removed,
  seconds: t.seconds,
  lost: false,
});
export const isOpen = (s: Task["status"]) => s === "working" || s === "waiting";

const waits = (k: TaskEvent["kind"]) => k === "question" || k === "proposed_plan";
const goesOn = (k: TaskEvent["kind"]) => k === "reply" || k === "plan_decision";

/** Follows a task as it works. A dropped connection is opened again from the
 *  last event received (see follow); only a refusal ends it as lost. */
export function useTask(task: Task, onEnd: () => void): Live {
  const [live, setLive] = useState(() => saved(task));
  const ended = useRef(onEnd);
  useEffect(() => {
    ended.current = onEnd;
  });
  const now = useRef(live.status);
  now.current = live.status;
  const open = isOpen(task.status);

  useEffect(() => {
    if (!open) {
      setLive(saved(task));
      return;
    }
    const from = task.events.at(-1)?.number ?? 0;
    let ticked = Date.now(),
      worked = task.seconds * 1000;
    let last = from;
    const stop = follow(
      () => `/api/agents/v1/tasks/${task.id}/events?after=${last}`,
      {
        change: (data) => {
          const x = numbered<TaskEvent>(data);
          last = Math.max(last, x.number);
          setLive((l) =>
            l.events.some((y) => y.number === x.number)
              ? l
              : {
                  ...l,
                  lost: false,
                  status: waits(x.kind) ? "waiting" : goesOn(x.kind) ? "working" : l.status,
                  events: [...l.events, x],
                },
          );
        },
        end: (data) => {
          stop();
          setLive((l) => ({ ...l, ...(data as TaskEnding), lost: false }));
          ended.current();
        },
      },
      () => {
        // Refused: signed out, or no longer on this matter.
        setLive((l) => ({ ...l, lost: true }));
        ended.current();
      },
    );
    const tick = setInterval(() => {
      const passed = Date.now() - ticked;
      ticked += passed;
      // Time spent waiting for a person is not the agent's.
      if (now.current === "working") worked += passed;
      const seconds = Math.round(worked / 1000);
      setLive((l) => (l.status === "working" && l.seconds !== seconds ? { ...l, seconds } : l));
    }, 1000);
    return () => {
      stop();
      clearInterval(tick);
    };
    // A saved task changes only when it has ended.
  }, [task.id, open]);
  return live;
}
