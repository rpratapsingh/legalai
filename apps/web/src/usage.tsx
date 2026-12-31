import { core, read, type Usage, type UsageLine, type UsageMore } from "@legalai/api-client";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Button, Eyebrow, Field, ErrorNote, Waiting } from "./ui";

const jobs: Record<string, string> = {
  scope_check: "Checking that a request is legal work",
  search_check: "Checking searches before they leave",
  research_answer: "Answers",
  legal_reasoning: "Legal reasoning",
  claim_support: "Checking sources",
  agent_lead: "Longer tasks",
  bulk_review: "Reading files one by one",
  date_sorting: "Sorting dates",
  embedding: "Making text searchable",
  drafting: "Drafting",
  second_reader: "Reading the answer a second time",
  query_rewrite: "Wording a question or a search",
  rerank: "Putting search results in order",
  ocr: "Reading scanned pages",
  vision_ocr: "Reading the hardest pages",
};
/** Plain words for a kind of work. One we have no words for still reads well. */
export const jobName = (job: string) => jobs[job] ?? job.replaceAll("_", " ").replace(/^./, (c) => c.toUpperCase());
const whole = (n: number) => n.toLocaleString("en-IN");
/** What the two long lists show: a search and a page each. */
type Find = { people: string; peoplePage: number; matters: string; mattersPage: number };
const everything: Find = { people: "", peoplePage: 1, matters: "", mattersPage: 1 };
const useUsage = (month?: string, find: Find = everything) =>
  useQuery<Usage>({
    queryKey: ["usage", month, find],
    placeholderData: keepPreviousData,
    queryFn: () =>
      read(
        core.GET("/v1/usage", {
          params: {
            query: {
              ...(month ? { month } : {}),
              ...(find.people ? { people: find.people } : {}),
              ...(find.peoplePage > 1 ? { peoplePage: find.peoplePage } : {}),
              ...(find.matters ? { matters: find.matters } : {}),
              ...(find.mattersPage > 1 ? { mattersPage: find.mattersPage } : {}),
            },
          },
        }),
      ),
  });
const PAGE = 50;
const share = (u: Usage) => (u.limit ? u.thisMonth / u.limit : 0);

/** Shown from 80% of the limit on, wherever an admin is in the control center. */
export function UsageWarning({ onOpen }: { onOpen: () => void }) {
  const u = useUsage().data;
  if (!u?.limit || share(u) < 0.8) return null;
  return (
    <div
      role="status"
      className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded border border-line bg-side px-4 py-3 text-[13px]"
    >
      <span>
        {share(u) >= 1
          ? "Your firm has used its limit for this month. New questions and tasks are refused. Work that is running finishes."
          : `Your firm has used ${Math.floor(share(u) * 100)}% of its limit for this month. At 100% new work is refused.`}
      </span>
      <Button quiet onClick={onOpen}>
        See usage
      </Button>
    </div>
  );
}

function months(now = new Date()) {
  return Array.from({ length: 12 }, (_, i) => {
    const d = new Date(Date.UTC(now.getFullYear(), now.getMonth() - i, 1));
    return {
      id: d.toISOString().slice(0, 7),
      name: d.toLocaleDateString("en-IN", { month: "long", year: "numeric", timeZone: "UTC" }),
    };
  });
}

/** The firm's switch for the work legalAI does by itself after files are added. */
export function AutomaticWork() {
  const cache = useQueryClient();
  const on = useQuery({ queryKey: ["automatic-work"], queryFn: () => read(core.GET("/v1/automatic-work")) });
  const save = useMutation({
    mutationFn: (v: boolean) => read(core.PUT("/v1/automatic-work", { body: { on: v } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["automatic-work"] }),
  });
  if (!on.data) return on.error ? <ErrorNote error={on.error} /> : null;
  return (
    <div className="mb-6 rounded border border-line p-4">
      <label className="flex cursor-pointer items-start gap-3">
        <input
          type="checkbox"
          className="mt-1"
          checked={on.data.on}
          disabled={save.isPending}
          onChange={(e) => save.mutate(e.target.checked)}
        />
        <span>
          <span className="block font-medium">Let legalAI work by itself after files are added</span>
          <span className="block text-[13px] text-soft">
            It titles and summarises each file, and a few minutes after a matter's files are read it goes over the whole
            matter: dates, problems and a case summary. This uses tokens within the monthly limit. Lawyers can still ask
            for it on a matter's dashboard when this is off.
          </span>
        </span>
      </label>
      {save.error && <ErrorNote error={save.error} />}
    </div>
  );
}

export function ModelUsage() {
  const [month, setMonth] = useState<string>();
  const [find, setFind] = useState(everything);
  const u = useUsage(month, find);
  return (
    <>
      <AutomaticWork />
      <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
        <p className="m-0 max-w-[620px] text-soft">
          How much the AI models read and wrote for your firm, counted in tokens. A token is about three quarters of an
          English word.
        </p>
        <label className="text-[13px] text-soft">
          Month
          <select
            value={month ?? ""}
            onChange={(e) => {
              setMonth(e.target.value || undefined);
              setFind(everything);
            }}
            className="mt-1 block rounded border border-line bg-page px-2 py-1.5 text-ink"
          >
            {months().map((m, i) => (
              <option key={m.id} value={i ? m.id : ""}>
                {m.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      {u.isPending && <Waiting>Adding it up…</Waiting>}
      {u.error && <ErrorNote error={u.error} retry={() => void u.refetch()} />}
      {u.data && (
        <div aria-busy={u.isPlaceholderData}>
          <p className="m-0 text-2xl font-semibold tabular-nums">
            {whole(u.data.tokens)} <span className="text-sm font-normal text-soft">tokens</span>
          </p>
          <Limit key={u.data.limit ?? 0} u={u.data} />
          {u.data.tokens === 0 ? (
            <p className="text-soft">Nothing was used in this month.</p>
          ) : (
            <div className="grid gap-x-10 gap-y-6 md:grid-cols-2">
              <Lines
                title="By kind of work"
                lines={u.data.jobs.map((l) => ({ ...l, name: jobName(l.name) }))}
                all={u.data.tokens}
              />
              <Lines
                title="By person"
                lines={u.data.people}
                all={u.data.tokens}
                more={u.data.morePeople}
                many="people"
                look={{
                  label: "Find a person",
                  words: find.people,
                  page: find.peoplePage,
                  found: u.data.peopleFound,
                  none: "No one with that name used the models this month.",
                  search: (people) => setFind((f) => ({ ...f, people, peoplePage: 1 })),
                  turn: (peoplePage) => setFind((f) => ({ ...f, peoplePage })),
                }}
              />
              <div className="md:col-span-2">
                <Lines
                  title="By matter"
                  lines={u.data.matters}
                  all={u.data.tokens}
                  more={u.data.moreMatters}
                  many="matters"
                  look={{
                    label: "Find a matter or client",
                    words: find.matters,
                    page: find.mattersPage,
                    found: u.data.mattersFound,
                    none: "No matter or client with that name used the models this month.",
                    search: (matters) => setFind((f) => ({ ...f, matters, mattersPage: 1 })),
                    turn: (mattersPage) => setFind((f) => ({ ...f, mattersPage })),
                  }}
                />
              </div>
            </div>
          )}
        </div>
      )}
    </>
  );
}

/** How a long list is searched and turned, 50 lines a page. */
type Look = {
  label: string;
  words: string;
  page: number;
  found: number;
  none: string;
  search: (words: string) => void;
  turn: (page: number) => void;
};

/** The lines of one page, then what matches but is not on it, added up in one line. */
function Lines({
  title,
  lines,
  all,
  more,
  many,
  look,
}: {
  title: string;
  lines: UsageLine[];
  all: number;
  more?: UsageMore;
  many?: string;
  look?: Look;
}) {
  const rows = more
    ? [
        ...lines,
        {
          name: `${whole(more.count)} more ${many}`,
          client: "",
          restricted: false,
          calls: more.calls,
          tokens: more.tokens,
        },
      ]
    : lines;
  return (
    <section>
      <Eyebrow className="mb-1">{title}</Eyebrow>
      {look && <Search look={look} />}
      {look?.words && look.found === 0 && <p className="m-0 py-2 text-[13px] text-soft">{look.none}</p>}
      <table className="w-full border-collapse text-[13px]">
        <thead className="sr-only">
          <tr>
            <th>Name</th>
            <th>Tokens</th>
            <th>Share</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((l, i) => (
            <tr key={`${l.name}${l.client}${i}`} className="border-t border-line">
              <td className="py-2 pr-3">
                <span className="block">{l.name}</span>
                {l.client && <span className="block text-xs text-soft">{l.client}</span>}
              </td>
              <td className="py-2 pr-3 text-right tabular-nums">{whole(l.tokens)}</td>
              <td className="w-14 py-2 text-right text-soft tabular-nums">
                {l.tokens * 100 < all ? "<1" : Math.round((l.tokens / all) * 100)}%
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {look && look.found > PAGE && <Pages look={look} />}
    </section>
  );
}

function Limit({ u }: { u: Usage }) {
  const cache = useQueryClient();
  const [text, setText] = useState(u.limit ? String(u.limit) : "");
  const n = Number(text.replace(/[,\s]/g, "")),
    fine = text.trim() === "" || (Number.isSafeInteger(n) && n > 0);
  const save = useMutation({
    mutationFn: () => read(core.PUT("/v1/usage-limit", { body: text.trim() ? { tokens: n } : {} })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["usage"] }),
  });
  return (
    <form
      className="mt-3 mb-7"
      onSubmit={(e) => {
        e.preventDefault();
        if (fine) save.mutate();
      }}
    >
      {u.limit && (
        <div className="mb-3 text-[13px]">
          <div
            role="progressbar"
            aria-label="Used this month"
            aria-valuenow={Math.min(100, Math.floor(share(u) * 100))}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-1.5 max-w-[420px] overflow-hidden rounded bg-side"
          >
            <div className="h-full bg-act" style={{ width: `${Math.min(100, share(u) * 100)}%` }} />
          </div>
          <span className="mt-1 block text-soft">
            {whole(u.thisMonth)} of {whole(u.limit)} used this month, {Math.floor(share(u) * 100)}%
          </span>
        </div>
      )}
      <div className="flex flex-wrap items-end gap-2">
        <div className="w-64">
          <Field
            label="Monthly limit in tokens, empty for none"
            inputMode="numeric"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </div>
        <Button quiet type="submit" disabled={!fine || save.isPending || (text.trim() ? n : undefined) === u.limit}>
          Save
        </Button>
      </div>
      {!fine && (
        <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
          Write a whole number, or leave it empty.
        </p>
      )}
      {save.error && <ErrorNote error={save.error} />}
    </form>
  );
}

/** A search box that asks once the typing stops. */
function Search({ look }: { look: Look }) {
  const [typed, setTyped] = useState(look.words);
  const { search, words } = look;
  useEffect(() => {
    const t = setTimeout(() => typed.trim() !== words && search(typed.trim()), 300);
    return () => clearTimeout(t);
  }, [typed, words, search]);
  return (
    <input
      type="search"
      aria-label={look.label}
      placeholder={look.label}
      value={typed}
      maxLength={100}
      onChange={(e) => setTyped(e.target.value)}
      className="mb-1 w-full max-w-[320px] rounded border border-line bg-page px-2 py-1.5 text-[13px]"
    />
  );
}

function Pages({ look }: { look: Look }) {
  const from = (look.page - 1) * PAGE + 1;
  const to = Math.min(look.page * PAGE, look.found);
  return (
    <div className="mt-2 flex items-center gap-2 text-[13px] text-soft">
      <span className="tabular-nums">
        {whole(from)}–{whole(to)} of {whole(look.found)}
      </span>
      <Button quiet disabled={look.page === 1} onClick={() => look.turn(look.page - 1)}>
        Previous
      </Button>
      <Button quiet disabled={to >= look.found} onClick={() => look.turn(look.page + 1)}>
        Next
      </Button>
    </div>
  );
}
