import { agents, type DateList, type Matter, read, type Source, type Topic } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type PointerEvent, useMemo, useRef, useState } from "react";
import { Summary } from "./dashboard";
import { canEdit } from "./data";
import { day } from "./format";
import { SavedFacts, Saving, useSaving } from "./savedfacts";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, ErrorNote, Field, Label, Waiting } from "./ui";

/** A question to start a new thread with. It is kept here, not in the address, because it holds words from the files. */
let asked: string | undefined;
export const askLater = (text: string) => {
  asked = text;
};
export const takeAsked = () => {
  const t = asked;
  asked = undefined;
  return t;
};

export const topicNames: Record<Topic, string> = {
  payment: "Payments",
  hearing: "Hearings and court",
  notice: "Notices and letters",
  delivery: "Deliveries",
  agreement: "Agreements",
  other: "Other",
};

/** One point on the timeline: found in a file, worked out by our code, or added by a lawyer. */
export type Point = {
  id: string;
  day: string;
  sentence: string;
  topic: Topic;
  from: "file" | "worked" | "lawyer";
  mine?: boolean;
  source?: Source;
  review?: string;
};

const DAY = 86_400_000;
const at = (iso: string) => Date.parse(`${iso}T00:00:00Z`);

/** Everything with a date a lawyer can place on a line. A date without a year has no place, nor one dismissed. */
export function points(list: DateList): Point[] {
  const file = (passageId: string, title: string, page: number): Source => ({
    kind: "file",
    passageId,
    title,
    citations: [],
    decided: "",
    paragraph: 0,
    page,
  });
  const out: Point[] = [
    ...list.dates
      .filter((d) => !d.noYear && d.review !== "dismissed")
      .map((d) => ({
        id: d.id,
        day: d.day,
        sentence: d.sentence,
        topic: d.topic,
        from: "file" as const,
        source: file(d.passageId, d.fileName, d.page),
        review: d.review,
      })),
    ...list.timeLimits
      .filter((l) => l.ends && l.review !== "dismissed")
      .map((l) => ({
        id: l.id,
        day: l.ends ?? "",
        sentence: l.sentence,
        topic: "other" as Topic,
        from: "worked" as const,
        source: file(l.passageId, l.fileName, l.page),
        review: l.review,
      })),
    ...list.added.map((a) => ({
      id: a.id,
      day: a.day,
      sentence: a.sentence,
      topic: a.topic,
      from: "lawyer" as const,
      mine: a.mine,
    })),
  ];
  return out.sort((a, b) => a.day.localeCompare(b.day) || a.id.localeCompare(b.id));
}

/** The period to show: all the points with a margin, and today. */
export function span(list: Point[], today = Date.now()): [number, number] {
  const days = [...list.map((p) => at(p.day)), today];
  const lo = Math.min(...days),
    hi = Math.max(...days),
    pad = Math.max((hi - lo) * 0.04, 7 * DAY);
  return [lo - pad, hi + pad];
}

export function CaseFacts({ matter }: { matter: Matter }) {
  const params = { path: { matterId: matter.id } };
  const brief = useQuery({
    queryKey: ["brief", matter.id],
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/brief", { params })),
  });
  const dates = useQuery({
    queryKey: ["dates", matter.id],
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/dates", { params })),
  });
  const [source, setSource] = useState<Source>();
  return (
    <div className="grid gap-8">
      <section>
        <Eyebrow as="h2">Case summary</Eyebrow>
        <div className="mt-2">
          {brief.isPending && <Waiting>Opening the summary…</Waiting>}
          {brief.error && <ErrorNote error={brief.error} />}
          {brief.data && <Summary b={brief.data} reading={0} onSource={setSource} />}
        </div>
      </section>
      <SavedFacts matter={matter} onSource={setSource} />
      <section>
        <Eyebrow as="h2">Dates and events</Eyebrow>
        {dates.isPending && <Waiting>Placing the dates…</Waiting>}
        {dates.error && <ErrorNote error={dates.error} retry={() => void dates.refetch()} />}
        {dates.data && <Timeline matter={matter} list={dates.data} onSource={setSource} />}
      </section>
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

function Timeline({ matter, list, onSource }: { matter: Matter; list: DateList; onSource: (s: Source) => void }) {
  const all = useMemo(() => points(list), [list]);
  const whole = useMemo(() => span(all), [all]);
  const [range, setRange] = useState<[number, number]>(whole);
  const [topic, setTopic] = useState<Topic | "">("");
  const [drag, setDrag] = useState<[number, number]>();
  const [picked, setPicked] = useState<string>();
  const line = useRef<HTMLDivElement>(null);
  const [lo, hi] = range;
  const where = (t: number) => ((t - lo) / (hi - lo)) * 100;
  const timeAt = (x: number) => {
    const box = line.current?.getBoundingClientRect();
    if (!box) return lo;
    return lo + ((x - box.left) / box.width) * (hi - lo);
  };
  const shown = all.filter((p) => (!topic || p.topic === topic) && at(p.day) >= lo && at(p.day) <= hi);
  const zoom = (by: number) => {
    const mid = (lo + hi) / 2,
      half = Math.max(((hi - lo) / 2) * by, 3 * DAY);
    setRange([mid - half, mid + half]);
  };
  const today = Date.now();
  const kinds = [...new Set(all.map((p) => p.topic))];
  const up = (e: PointerEvent<HTMLDivElement>) => {
    if (!drag) return;
    const a = Math.min(drag[0], timeAt(e.clientX)),
      b = Math.max(drag[0], timeAt(e.clientX));
    setDrag(undefined);
    if (b - a > DAY) setRange([a, b]);
  };
  if (all.length === 0)
    return (
      <>
        <p className="m-0 mt-2 text-soft">
          No dates yet. legalAI finds them when it goes over the matter, and you can add your own.
        </p>
        {canEdit(matter) && <AddDate matter={matter} />}
      </>
    );
  return (
    <div className="mt-2">
      <div className="mb-3 flex flex-wrap items-end gap-2">
        <label className="text-[13px] text-soft">
          Show
          <select
            value={topic}
            onChange={(e) => setTopic(e.target.value as Topic | "")}
            className="mt-1 block rounded border border-line bg-page px-2 py-1.5 text-ink"
          >
            <option value="">Every kind</option>
            {kinds.map((k) => (
              <option key={k} value={k}>
                {topicNames[k]}
              </option>
            ))}
          </select>
        </label>
        <Button quiet onClick={() => zoom(0.5)}>
          Zoom in
        </Button>
        <Button quiet onClick={() => zoom(2)}>
          Zoom out
        </Button>
        <Button quiet disabled={lo === whole[0] && hi === whole[1]} onClick={() => setRange(whole)}>
          The whole matter
        </Button>
        <span className="ml-auto text-[13px] text-soft">
          {day(new Date(lo).toISOString())} to {day(new Date(hi).toISOString())}. Drag over the line to choose a period.
        </span>
      </div>
      <div
        ref={line}
        role="img"
        aria-label={`A timeline of ${shown.length} dates. The same dates are listed below.`}
        className="relative h-20 cursor-crosshair touch-none select-none rounded border border-line bg-page"
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          const t = timeAt(e.clientX);
          setDrag([t, t]);
        }}
        onPointerMove={(e) => drag && setDrag([drag[0], timeAt(e.clientX)])}
        onPointerUp={up}
      >
        <div className="absolute inset-x-0 top-1/2 h-px bg-line" />
        {today >= lo && today <= hi && (
          <div className="absolute inset-y-0 w-px bg-accent" style={{ left: `${where(today)}%` }}>
            <span className="absolute top-0.5 left-1 text-[11px] text-accent">Today</span>
          </div>
        )}
        {drag && (
          <div
            className="absolute inset-y-0 bg-side opacity-70"
            style={{ left: `${where(Math.min(...drag))}%`, width: `${Math.abs(where(drag[1]) - where(drag[0]))}%` }}
          />
        )}
        {shown.map((p) => (
          <button
            key={p.id}
            type="button"
            title={`${day(p.day)}: ${p.sentence}`}
            aria-label={`${day(p.day)}: ${p.sentence}`}
            onPointerDown={(e) => e.stopPropagation()}
            onClick={() => {
              setPicked(p.id);
              document.getElementById(`date-${p.id}`)?.scrollIntoView({ block: "nearest" });
            }}
            className={`absolute top-1/2 h-3 w-3 -translate-x-1/2 -translate-y-1/2 cursor-pointer rounded-full border-2 border-page ${p.from === "lawyer" ? "bg-open" : p.from === "worked" ? "bg-warn" : "bg-ink"} ${picked === p.id ? "ring-2 ring-ink" : ""}`}
            style={{ left: `${where(at(p.day))}%` }}
          />
        ))}
      </div>
      <p className="m-0 mt-1.5 flex flex-wrap gap-4 text-[12px] text-soft">
        <span>● Found in a file</span>
        <span className="text-warn">● Worked out by us from a period</span>
        <span className="text-open">● Added by a lawyer</span>
      </p>
      <List matter={matter} list={shown} picked={picked} onSource={onSource} />
      {shown.length < all.length && (
        <p className="m-0 mt-2 text-[13px] text-soft">
          {all.length - shown.length} more {all.length - shown.length === 1 ? "date is" : "dates are"} outside this
          view.
        </p>
      )}
      {canEdit(matter) && <AddDate matter={matter} />}
    </div>
  );
}

function List({
  matter,
  list,
  picked,
  onSource,
}: {
  matter: Matter;
  list: Point[];
  picked?: string;
  onSource: (s: Source) => void;
}) {
  const go = useNavigate();
  const cache = useQueryClient();
  const [saved, setSaved] = useState<string[]>([]);
  const saving = useSaving(matter.id);
  const keep = (p: Point) => {
    const text = p.from === "file" ? p.sentence /* it holds the date */ : `${day(p.day)}: ${p.sentence}`;
    const passageIds = p.source ? [p.source.passageId] : undefined;
    void saving.save([{ id: crypto.randomUUID(), text: text.slice(0, 500), passageIds }]).then(
      (kept) => kept.length > 0 && setSaved((s) => [...s, p.id]),
      () => undefined, // shown above the list
    );
  };
  const remove = useMutation({
    mutationFn: (id: string) => read(agents.DELETE("/v1/added-dates/{itemId}", { params: { path: { itemId: id } } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["dates", matter.id] }),
  });
  return (
    <>
      <Saving of={{ ...saving, done: [] }} />
      <ul className="m-0 mt-4 list-none border-b border-line p-0">
        {list.map((p) => (
          <li
            key={p.id}
            id={`date-${p.id}`}
            className={`flex flex-wrap items-baseline gap-x-4 gap-y-1 border-t border-line py-2.5 ${picked === p.id ? "bg-side" : ""}`}
          >
            <span className="w-28 shrink-0 font-medium tabular-nums">{day(p.day)}</span>
            <span className="min-w-0 flex-1">
              {p.sentence}{" "}
              {p.source && (
                <button
                  type="button"
                  className="cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft underline decoration-line underline-offset-2 hover:text-ink"
                  onClick={() => p.source && onSource(p.source)}
                >
                  {p.source.title}, page {p.source.page}
                </button>
              )}
              <span className="mt-1 flex flex-wrap gap-3 text-[13px]">
                {canEdit(matter) && (
                  <button
                    type="button"
                    className="cursor-pointer border-0 bg-transparent p-0 text-soft underline underline-offset-2 hover:text-ink"
                    onClick={() => {
                      askLater(
                        `What happened on ${day(p.day)}? ${p.from === "lawyer" ? "We noted" : "The papers say"}: “${p.sentence}”`,
                      );
                      void go({ to: "/new", search: { matter: matter.id } });
                    }}
                  >
                    Ask about this
                  </button>
                )}
                {canEdit(matter) &&
                  (saved.includes(p.id) ? (
                    <span className="text-ok">Saved to the case facts</span>
                  ) : (
                    <button
                      type="button"
                      disabled={saving.busy}
                      className="cursor-pointer border-0 bg-transparent p-0 text-soft underline underline-offset-2 hover:text-ink"
                      onClick={() => keep(p)}
                    >
                      Save as fact
                    </button>
                  ))}
                {p.from === "lawyer" && canEdit(matter) && (
                  <button
                    type="button"
                    className="cursor-pointer border-0 bg-transparent p-0 text-soft underline underline-offset-2 hover:text-ink"
                    onClick={() => remove.mutate(p.id)}
                  >
                    Remove
                  </button>
                )}
              </span>
            </span>
            <Label>{topicNames[p.topic]}</Label>
            {p.from === "lawyer" && <Label look="open">{p.mine ? "Added by you" : "Added by a colleague"}</Label>}
            {p.from === "worked" && <Label look="warn">Worked out by us</Label>}
            {p.review === "confirmed" && <Label look="ok">Confirmed</Label>}
          </li>
        ))}
      </ul>
    </>
  );
}

function AddDate({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [when, setWhen] = useState("");
  const [what, setWhat] = useState("");
  const add = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/added-dates", {
          params: { path: { matterId: matter.id } },
          body: { id: crypto.randomUUID(), day: when, sentence: what },
        }),
      ),
    onSuccess: async () => {
      await cache.invalidateQueries({ queryKey: ["dates", matter.id] });
      setWhen("");
      setWhat("");
    },
  });
  return (
    <form
      className="mt-4 flex flex-wrap items-end gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (when && what.trim()) add.mutate();
      }}
    >
      <div className="w-44">
        <Field label="Add a date" type="date" value={when} onChange={(e) => setWhen(e.target.value)} />
      </div>
      <div className="min-w-60 flex-1">
        <Field label="What happened or is due" maxLength={500} value={what} onChange={(e) => setWhat(e.target.value)} />
      </div>
      <Button type="submit" disabled={!when || !what.trim() || add.isPending}>
        Add
      </Button>
      {add.error && <ErrorNote error={add.error} />}
    </form>
  );
}
