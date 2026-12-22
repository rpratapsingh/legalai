import type {
  ProposedDraft,
  ProposedReview,
  ProposedTable,
  Source,
  Task,
  TaskEnding,
  TaskEvent,
  TaskPart,
  TaskStep,
} from "@legalai/api-client";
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
  steps: number;
  parts: TaskPart[];
  tables: ProposedTable[];
  drafts: ProposedDraft[];
  reviews: ProposedReview[];
};

/** Puts events in the order they happened. A step comes twice, when it starts
 *  and when it ends, and stays where it started. */
export function view(events: TaskEvent[]): View {
  const items: Item[] = [],
    paragraphs: View["paragraphs"] = [];
  const parts = new Map<string, TaskPart>(); // keeps the order they were made in
  let plan: View["plan"] = [];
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
    else if (e.kind === "table" && e.table) tables.push(e.table);
    else if (e.kind === "draft" && e.draft) drafts.push(e.draft);
    else if (e.kind === "contract" && e.contract) reviews.push(e.contract);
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
    steps: items.filter((x) => x.kind === "step").length,
    parts: [...parts.values()],
    tables,
    drafts,
    reviews,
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

/** Follows a task as it works. The browser reconnects by itself and continues
 *  from the last event it received. */
export function useTask(task: Task, onEnd: () => void): Live {
  const [live, setLive] = useState(() => saved(task));
  const ended = useRef(onEnd);
  useEffect(() => {
    ended.current = onEnd;
  });
  const open = isOpen(task.status);

  useEffect(() => {
    if (!open) {
      setLive(saved(task));
      return;
    }
    const from = task.events.at(-1)?.number ?? 0,
      began = Date.now() - task.seconds * 1000;
    const stream = new EventSource(`/api/agents/v1/tasks/${task.id}/events?after=${from}`);
    stream.addEventListener("change", (e) => {
      const x = JSON.parse((e as MessageEvent<string>).data) as TaskEvent;
      setLive((l) =>
        l.events.some((y) => y.number === x.number)
          ? l
          : {
              ...l,
              lost: false,
              status: x.kind === "question" ? "waiting" : x.kind === "reply" ? "working" : l.status,
              events: [...l.events, x],
            },
      );
    });
    stream.addEventListener("end", (e) => {
      stream.close();
      const end = JSON.parse((e as MessageEvent<string>).data) as TaskEnding;
      setLive((l) => ({ ...l, ...end, lost: false }));
      ended.current();
    });
    stream.onerror = () => {
      // Closed means refused: signed out, or no longer on this matter.
      if (stream.readyState === EventSource.CLOSED) {
        setLive((l) => ({ ...l, lost: true }));
        ended.current();
      }
    };
    const tick = setInterval(
      () => setLive((l) => (isOpen(l.status) ? { ...l, seconds: Math.round((Date.now() - began) / 1000) } : l)),
      1000,
    );
    return () => {
      stream.close();
      clearInterval(tick);
    };
    // A saved task changes only when it has ended.
  }, [task.id, open]);
  return live;
}
