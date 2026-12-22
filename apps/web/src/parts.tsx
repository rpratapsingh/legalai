import { agents, type PartDetail, type PartVersion, read, type Source, type TaskPart } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { day } from "./format";
import { Paragraphs } from "./thread";
import { gone } from "./data";
import { Button, ChevronRight, Eyebrow, Label, type Look, Panel, ErrorNote, Waiting } from "./ui";

const states: Record<TaskPart["status"], { text: string; look: Look }> = {
  queued: { text: "Open", look: "open" },
  working: { text: "Reading", look: "open" },
  reported: { text: "Reported", look: "ok" },
  nothing: { text: "Nothing found", look: "plain" },
  refused: { text: "Not done", look: "plain" },
  failed: { text: "Could not be read", look: "gap" },
  stopped: { text: "Stopped", look: "plain" },
};
const busy = (s: TaskPart["status"]) => s === "queued" || s === "working";
export const partsDone = (all: TaskPart[]) =>
  `${all.filter((p) => !busy(p.status)).length} of ${all.length} ${all.length === 1 ? "part" : "parts"} done`;

/** The parts of a big job, one file each, in the order they were made. */
export function PartList({ parts, onOpen }: { parts: TaskPart[]; onOpen: (id: string) => void }) {
  const [all, setAll] = useState(false);
  const shown = all ? parts : parts.slice(0, 12);
  return (
    <div className="my-3">
      <ul aria-label="Parts of this work" className="m-0 list-none rounded border border-line p-0">
        {shown.map((p) => (
          <li key={p.id} className="border-line not-first:border-t">
            <button
              type="button"
              onClick={() => onOpen(p.id)}
              className="flex w-full cursor-pointer items-center gap-3 bg-transparent px-3 py-2 text-left hover:bg-side"
            >
              <span className="min-w-0 flex-1 truncate">
                {p.title}
                {p.version > 1 && <span className="ml-2 text-xs text-soft">version {p.version}</span>}
              </span>
              <Label look={states[p.status].look}>
                {states[p.status].text}
                {p.status === "reported" && ` · ${p.found}`}
              </Label>
              <ChevronRight size={13} aria-hidden className="shrink-0 text-soft" />
            </button>
          </li>
        ))}
      </ul>
      {parts.length > shown.length && (
        <Button quiet className="mt-2" onClick={() => setAll(true)}>
          Show all {parts.length}
        </Button>
      )}
    </div>
  );
}

type Props = {
  open: string;
  parts: TaskPart[];
  canEdit: boolean;
  onOpen: (id: string) => void;
  onSource: (s: Source) => void;
  onClose: () => void;
  onChanged: () => void;
};

/** The list of parts, or one part with its record. */
export function PartPanel(p: Props) {
  if (p.open !== "all") return <Part key={p.open} {...p} />;
  return (
    <Panel
      label="Parts"
      onClose={p.onClose}
      title={<h2 className="m-0 text-[15px] font-semibold">Parts of this work</h2>}
      top={<p className="my-1 text-[13px] text-soft">{partsDone(p.parts)}</p>}
    >
      <PartList parts={p.parts} onOpen={p.onOpen} />
    </Panel>
  );
}

const points = (v: PartVersion) =>
  v.points.map((x, i) => ({ number: i, text: x.text, sources: x.sources, warning: x.warning }));
const none: Partial<Record<TaskPart["status"], string>> = {
  nothing: "Nothing in this file answers that, or no point could be supported with a source.",
  failed: "The file could not be read. Nothing is known about it yet.",
  refused: "That isn't something legalAI does.",
  stopped: "Stopped before it was finished.",
};

function Part({ open, canEdit, onOpen, onSource, onClose, onChanged }: Props) {
  const queries = useQueryClient();
  const key = ["part", open];
  const part = useQuery<PartDetail>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/parts/{partId}", { params: { path: { partId: open } } })),
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.versions.some((v) => busy(v.status)) ? 1500 : false),
  });
  const [text, setText] = useState("");
  const attempt = useRef<{ key: string; id: string }>(undefined);
  const ask = useMutation({
    mutationFn: async (kind: "question" | "improve") => {
      const now = kind + text.trim();
      if (attempt.current?.key !== now) attempt.current = { key: now, id: crypto.randomUUID() }; // a retry asks the same thing once
      await read(
        agents.POST("/v1/parts/{partId}/versions", {
          params: { path: { partId: open } },
          body: { id: attempt.current.id, kind, text: text.trim() },
        }),
      );
      attempt.current = undefined;
    },
    onSuccess: () => {
      setText("");
      return queries.invalidateQueries({ queryKey: key });
    },
  });
  const d = part.data;
  const using = d?.versions.find((v) => v.id === (d.current ?? d.id));
  const asked = d?.versions.filter((v) => v.kind !== "first") ?? [];
  const waits = d?.versions.some((v) => busy(v.status)) ?? false;
  // A new version changes the row in the thread too.
  const before = useRef(d?.current);
  useEffect(() => {
    if (before.current && d?.current !== before.current) onChanged();
    before.current = d?.current;
  }, [d?.current]);
  return (
    <Panel
      label="Part"
      onClose={onClose}
      onBack={() => onOpen("all")}
      title={<h2 className="m-0 text-[15px] leading-snug font-semibold wrap-anywhere">{d?.title ?? "Part"}</h2>}
      top={
        using && (
          <p className="my-1.5 flex items-center gap-2 text-[13px] text-soft">
            <Label look={states[using.status].look}>{states[using.status].text}</Label>
            {day(using.createdAt)}
          </p>
        )
      }
    >
      {part.isPending && <Waiting>Opening the part…</Waiting>}
      {part.error && <ErrorNote error={part.error} retry={() => void part.refetch()} />}
      {d && using && (
        <div className="text-[13px]">
          <Eyebrow as="h3" className="mt-4 mb-1">
            What it covers
          </Eyebrow>
          <p className="m-0">{d.covers}</p>
          <Eyebrow as="h3" className="mt-4 mb-1">
            Latest
          </Eyebrow>
          {busy(using.status) ? (
            <p role="status" className="m-0 text-soft">
              Reading the file from start to end…
            </p>
          ) : using.points.length ? (
            <Paragraphs all={points(using)} onSource={onSource} />
          ) : (
            <p className="m-0 text-soft">{none[using.status]}</p>
          )}
          {using.removed > 0 && (
            <p className="m-0 text-soft">
              {using.removed} {using.removed === 1 ? "point" : "points"} removed: no supporting source found.
            </p>
          )}
          <Eyebrow as="h3" className="mt-5 mb-2">
            Ask or improve
          </Eyebrow>
          {asked.map((v) => (
            <div key={v.id} className="mb-3 border-l-2 border-line pl-3">
              <p className="m-0 mb-1 font-medium">
                {v.asked}
                <span className="ml-2 text-xs font-normal text-soft">
                  {v.kind === "question" ? "Question" : v.id === d.current ? "Improved, in use" : "Improvement"}
                </span>
              </p>
              {busy(v.status) ? (
                <p role="status" className="m-0 text-soft">
                  Reading the file again…
                </p>
              ) : v.kind === "question" && v.points.length ? (
                <Paragraphs all={points(v)} onSource={onSource} />
              ) : v.kind === "improve" && v.status === "reported" ? null : (
                <p className="m-0 text-soft">
                  {none[v.status]}
                  {v.kind === "improve" && " The earlier version stays in use."}
                </p>
              )}
            </div>
          ))}
          {canEdit && (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (text.trim() && !waits && !ask.isPending) ask.mutate("question");
              }}
            >
              <textarea
                aria-label="Ask this part, or ask it to improve"
                placeholder="Ask this part, or ask it to improve…"
                rows={2}
                maxLength={1000}
                value={text}
                onChange={(e) => setText(e.target.value)}
                className="block w-full resize-none rounded border border-line bg-page px-3 py-2 text-sm text-ink outline-none placeholder:text-soft focus:border-soft"
              />
              {ask.error && <ErrorNote error={ask.error} />}
              <div className="mt-2 flex gap-2">
                <Button type="submit" disabled={!text.trim() || waits || ask.isPending}>
                  Ask
                </Button>
                <Button quiet disabled={!text.trim() || waits || ask.isPending} onClick={() => ask.mutate("improve")}>
                  Improve
                </Button>
              </div>
              <p className="mt-2 text-xs text-soft">
                A question changes nothing. An improvement reads the file again, and later answers in this thread use
                the new version. The answer above stays as it was.
              </p>
            </form>
          )}
        </div>
      )}
    </Panel>
  );
}
