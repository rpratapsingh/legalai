import {
  ApiError,
  core,
  type CourtRecord,
  type Matter,
  type OutsideLog,
  type OutsideSearch,
  type OutsideSearches,
  type PlannedSearch,
  read,
} from "@legalai/api-client";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useMe } from "./data";
import { count } from "./sources";
import { Button, ErrorNote, Eyebrow, Field, Label, Waiting } from "./ui";

/** Why our code did not send a search. */
const heldBecause: Record<string, string> = {
  named: "It still held a name, a figure or words from the files.",
  empty: "Too little was left once names and figures were taken out.",
  points: "The words could tell a stranger whose matter this is.",
  unchecked: "The second check gave no clear answer.",
  not_allowed: "The firm or the matter does not allow it.",
};
const takenOut: Record<string, string> = {
  name: "a name",
  amount: "an amount",
  date: "a date",
  number: "a number",
  "words in another script": "words that are not in Latin letters",
};

export const mostWords = 16;
const wordsIn = (s: string) => s.trim().split(/\s+/).filter(Boolean).length;
export const fits = (words: string) => wordsIn(words) > 0 && wordsIn(words) <= mostWords;

/** What the lawyer does with each search of a plan. One that is not ticked stays here. */
export type Choices = Record<string, { send: boolean; words: string }>;

/** The searches a plan would send outside, word for word. */
export function PlannedSearches({
  searches,
  chosen,
  onChange,
  disabled,
}: {
  searches: PlannedSearch[];
  chosen: Choices;
  onChange: (next: Choices) => void;
  disabled: boolean;
}) {
  return (
    <fieldset className="m-0 mt-3 border-0 p-0" disabled={disabled}>
      <legend className="p-0">
        <Eyebrow as="h4" className="mb-1">
          Searches outside the firm
        </Eyebrow>
      </legend>
      <p className="m-0 mb-2 text-soft">
        Tick the ones to send. Exactly these words leave the firm, and an admin can read them in the log. If a name, a
        figure or words from the files are still in them, the search is held back.
      </p>
      <ul className="m-0 grid list-none gap-2 p-0">
        {searches.map((s) => {
          const c = chosen[s.id] ?? { send: false, words: s.words };
          const set = (over: Partial<typeof c>) => onChange({ ...chosen, [s.id]: { ...c, ...over } });
          const where = [s.sourceName, s.courtName].filter(Boolean).join(", ");
          return (
            <li key={s.id} className="rounded border border-line p-2.5">
              <label className="flex cursor-pointer items-center gap-2">
                <input type="checkbox" checked={c.send} onChange={(e) => set({ send: e.target.checked })} />
                <span className="font-medium">Send to {where}</span>
              </label>
              <input
                aria-label={`Words for ${where}`}
                value={c.words}
                maxLength={160}
                onChange={(e) => set({ words: e.target.value })}
                className="mt-1.5 block w-full rounded border border-line bg-page px-2 py-1.5 text-sm text-ink"
              />
              {s.takenOut.length > 0 && (
                <p className="m-0 mt-1 text-soft">
                  Our code took out {s.takenOut.map((t) => takenOut[t] ?? t).join(", ")}.
                </p>
              )}
              {c.send && !fits(c.words) && (
                <p role="alert" className="m-0 mt-1 text-warn">
                  Use between 1 and {mostWords} words.
                </p>
              )}
            </li>
          );
        })}
      </ul>
    </fieldset>
  );
}

const safeLink = (link: string) => /^https?:\/\//.test(link);

/** What the approved searches brought. Each is something to look at, never a source. */
export function OutsideResults({ all }: { all: OutsideSearch[] }) {
  if (all.length === 0) return null;
  return (
    <section aria-label="Searches outside the firm" className="mb-3 rounded border border-line p-3 text-[13px]">
      <h3 className="m-0 text-[13px] font-semibold">Leads from outside the firm</h3>
      <p className="m-0 mt-0.5 mb-2 text-soft">
        Not checked, and never a source of the answer. Read the original before you rely on one.
      </p>
      {all.map((s) => (
        <div key={s.id} className="border-t border-line py-2">
          <p className="m-0">
            <span className="font-medium">“{s.words}”</span>{" "}
            <span className="text-soft">{[s.source, s.court].filter(Boolean).join(", ")}</span>
          </p>
          {s.state === "held" ? (
            <p className="m-0 mt-1 text-warn">Held back, so nothing left the firm. {heldBecause[s.reason]}</p>
          ) : s.state === "failed" ? (
            <p className="m-0 mt-1 text-warn">No answer came back. The words may have reached the source.</p>
          ) : s.leads.length === 0 ? (
            <p className="m-0 mt-1 text-soft">It found nothing.</p>
          ) : (
            <ul className="m-0 mt-1 list-disc pl-5">
              {s.leads.map((l) => (
                <li key={l.link + l.title} className="py-0.5">
                  {safeLink(l.link) ? (
                    <a href={l.link} target="_blank" rel="noopener noreferrer" className="text-ink underline">
                      {l.title}
                    </a>
                  ) : (
                    l.title
                  )}
                  {l.detail && <span className="block text-soft">{l.detail}</span>}
                </li>
              ))}
            </ul>
          )}
        </div>
      ))}
    </section>
  );
}

/** The matter's own switch. Anyone on the matter turns it on; its owner or an admin turns it off. */
export function NeverOutside({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const allowed = useMe().data?.outsideSearches;
  const params = { path: { matterId: matter.id } };
  const key = ["kept-inside", matter.id];
  const kept = useQuery({
    queryKey: key,
    enabled: !!allowed,
    queryFn: () => read(core.GET("/v1/matters/{matterId}/kept-inside", { params })),
  });
  const save = useMutation({
    mutationFn: (on: boolean) =>
      on
        ? read(core.PUT("/v1/matters/{matterId}/kept-inside", { params }))
        : read(core.DELETE("/v1/matters/{matterId}/kept-inside", { params })),
    onSettled: () => cache.invalidateQueries({ queryKey: key }),
  });
  if (!allowed || !kept.data) return kept.error ? <ErrorNote error={kept.error} /> : null;
  const { on, mayStop } = kept.data;
  return (
    <section>
      <label className="flex cursor-pointer items-start gap-3">
        <input
          type="checkbox"
          className="mt-1"
          checked={on}
          disabled={save.isPending || (on && !mayStop)}
          onChange={(e) => save.mutate(e.target.checked)}
        />
        <span>
          <span className="block font-medium">Never search outside for this matter</span>
          <span className="block text-[13px] text-soft">
            {on && !mayStop
              ? "Only the matter's owner or an admin can turn this off."
              : "No plan can then propose a search outside the firm. Anyone on the matter can turn this on; only its owner or an admin can turn it off."}
          </span>
        </span>
      </label>
      {save.error && <ErrorNote error={save.error} />}
    </section>
  );
}

const kindOf = { judgments: "Judgments", site: "An official site", court: "A court's site, for new matters" };

/** The firm's switch, its sources, the matters kept inside and the log, for admins. */
export function OutsideAdmin() {
  const cache = useQueryClient();
  const now = useQuery<OutsideSearches>({
    queryKey: ["outside"],
    queryFn: () => read(core.GET("/v1/outside-searches")),
  });
  const save = useMutation({
    mutationFn: (v: { on: boolean; sources: string[] }) => read(core.PUT("/v1/outside-searches", { body: v })),
    onSettled: () => Promise.all(["outside", "me", "courts"].map((k) => cache.invalidateQueries({ queryKey: [k] }))),
  });
  if (now.isPending) return <Waiting>Loading outside searches…</Waiting>;
  if (now.error) return <ErrorNote error={now.error} retry={() => void now.refetch()} />;
  const { on, sources, keptInside, more } = now.data;
  const allowed = sources.filter((s) => s.allowed).map((s) => s.id);
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        A plan can propose a search on a public site. Nothing is sent until a lawyer has seen the exact words and ticked
        them. Our code first takes out names, amounts, dates, numbers and words copied from the files.
      </p>
      <div className="mb-6 rounded border border-line p-4">
        <label className="flex cursor-pointer items-start gap-3">
          <input
            type="checkbox"
            className="mt-1"
            checked={on}
            disabled={save.isPending || (!on && sources.length === 0)}
            onChange={(e) => save.mutate({ on: e.target.checked, sources: allowed })}
          />
          <span>
            <span className="block font-medium">Allow searches outside the firm</span>
            <span className="block text-[13px] text-soft">
              Turned off, nothing leaves, and no plan proposes a search. The sources below are the only ones that can
              ever be asked.
            </span>
          </span>
        </label>
        {sources.length === 0 ? (
          <p className="mt-3 mb-0 text-[13px] text-soft">No source is set up for this installation.</p>
        ) : (
          <fieldset className="m-0 mt-3 border-0 p-0 pl-7" disabled={save.isPending}>
            <legend className="sr-only">Sources the firm allows</legend>
            {sources.map((s) => (
              <label key={s.id} className="flex cursor-pointer items-center gap-2 py-1">
                <input
                  type="checkbox"
                  checked={s.allowed}
                  onChange={(e) =>
                    save.mutate({
                      on,
                      sources: e.target.checked ? [...allowed, s.id] : allowed.filter((x) => x !== s.id),
                    })
                  }
                />
                <span>{s.name}</span>
                <span className="text-[13px] text-soft">{kindOf[s.kind]}</span>
              </label>
            ))}
          </fieldset>
        )}
        {on && allowed.length === 0 && (
          <p className="mt-2 mb-0 text-[13px] text-warn">Tick a source, or nothing can be searched.</p>
        )}
        {save.error && <ErrorNote error={save.error} />}
      </div>
      <Eyebrow as="h2">Matters that are never searched for</Eyebrow>
      {keptInside.length === 0 ? (
        <p className="mt-1 mb-6 text-[13px] text-soft">None. Anyone on a matter can turn this on, on its dashboard.</p>
      ) : (
        <ul className="m-0 mt-1 mb-6 list-none border-b border-line p-0">
          {keptInside.map((k) => (
            <KeptMatter key={k.matterId} {...k} />
          ))}
          {more && <li className="border-t border-line py-2 text-[13px] text-soft">There are more than these.</li>}
        </ul>
      )}
      <SearchLog />
    </>
  );
}

function KeptMatter({ matterId, matter, client }: { matterId: string; matter: string; client: string }) {
  const cache = useQueryClient();
  const stop = useMutation({
    mutationFn: () => read(core.DELETE("/v1/matters/{matterId}/kept-inside", { params: { path: { matterId } } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["outside"] }),
  });
  return (
    <li className="flex flex-wrap items-center justify-between gap-3 border-t border-line py-2">
      <span>
        {matter} <span className="text-[13px] text-soft">{client}</span>
      </span>
      <Button quiet disabled={stop.isPending} aria-label={`Allow searches for ${matter}`} onClick={() => stop.mutate()}>
        Allow searches
      </Button>
      {stop.error && <ErrorNote error={stop.error} />}
    </li>
  );
}

const states = { sending: "Being sent", sent: "Sent", failed: "No answer", held: "Held back" } as const;

function SearchLog() {
  const log = useInfiniteQuery<OutsideLog, Error, { pages: OutsideLog[] }, string[], number | undefined>({
    queryKey: ["outside", "log"],
    initialPageParam: undefined,
    queryFn: ({ pageParam }) =>
      read(core.GET("/v1/outside-searches/log", { params: { query: { before: pageParam } } })),
    getNextPageParam: (last) => (last.more ? last.searches.at(-1)?.number : undefined),
  });
  const all = log.data?.pages.flatMap((p) => p.searches) ?? [];
  return (
    <section>
      <Eyebrow as="h2">Every search, word for word</Eyebrow>
      {log.isPending && <Waiting>Loading the log…</Waiting>}
      {log.error && <ErrorNote error={log.error} retry={() => void log.refetch()} />}
      {log.data && all.length === 0 && <p className="mt-1 text-[13px] text-soft">Nothing was sent or held back.</p>}
      <ol className="m-0 mt-1 list-none p-0">
        {all.map((e) => (
          <li key={e.number} className="border-t border-line py-2.5">
            <div className="flex flex-wrap items-baseline justify-between gap-x-3">
              <span className={e.restricted ? "text-soft" : "font-medium"}>
                {e.restricted ? "The words of a restricted matter are not shown" : `“${e.words}”`}
              </span>
              <Label look={e.state === "held" || e.state === "failed" ? "warn" : undefined}>{states[e.state]}</Label>
            </div>
            <p className="m-0 mt-0.5 text-[13px] text-soft">
              {[
                e.who,
                e.matter ? [e.matter, e.client].filter(Boolean).join(", ") : "for a new matter",
                [e.source, e.court].filter(Boolean).join(", "),
                e.state === "sent" ? count(e.results, "result") : "",
                new Date(e.at).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short" }),
              ]
                .filter(Boolean)
                .join(" · ")}
            </p>
            {e.state === "held" && <p className="m-0 mt-0.5 text-[13px] text-warn">{heldBecause[e.reason]}</p>}
          </li>
        ))}
      </ol>
      {log.hasNextPage && (
        <Button quiet disabled={log.isFetchingNextPage} onClick={() => void log.fetchNextPage()}>
          {log.isFetchingNextPage ? "Loading…" : "Show older"}
        </Button>
      )}
    </section>
  );
}

/** The courts where a case can be looked up. None unless the firm allows it. */
export function useCourts() {
  const allowed = useMe().data?.outsideSearches;
  return (
    useQuery({
      queryKey: ["courts"],
      enabled: !!allowed,
      queryFn: async () => (await read(core.GET("/v1/courts"))).courts,
    }).data ?? []
  );
}

/** Finds a case by its number and asks which side the client is on. */
export function CourtLookup({
  onUse,
  onCancel,
}: {
  onUse: (record: CourtRecord, side: "petitioner" | "respondent") => void;
  onCancel: () => void;
}) {
  const courts = useCourts();
  const [court, setCourt] = useState("");
  const [type, setType] = useState("");
  const [number, setNumber] = useState("");
  const [year, setYear] = useState("");
  const at = courts.find((c) => c.id === (court || courts[0]?.id));
  const caseType = type || at?.caseTypes[0] || "";
  const find = useMutation({
    mutationFn: () =>
      read(core.POST("/v1/court-record", { body: { court: at!.id, caseType, number, year: Number(year) } })),
  });
  if (!at) return null;
  const change = (set: (v: string) => void) => (e: { target: { value: string } }) => {
    find.reset();
    set(e.target.value);
  };
  const pick = "mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink";
  const ready = /^\d{1,7}$/.test(number) && Number(number) > 0 && /^(19|20)\d\d$/.test(year);
  const status = find.error instanceof ApiError ? find.error.status : 0;
  return (
    <div className="grid gap-3">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <label className="block text-[13px]">
          <span className="text-soft">Court</span>
          <select
            value={at.id}
            onChange={(e) => {
              change(setCourt)(e);
              setType("");
            }}
            className={pick}
          >
            {courts.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
        <label className="block text-[13px]">
          <span className="text-soft">Case type</span>
          <select value={caseType} onChange={change(setType)} className={pick}>
            {at.caseTypes.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </label>
        <Field label="Number" inputMode="numeric" maxLength={7} value={number} onChange={change(setNumber)} />
        <Field label="Year" inputMode="numeric" maxLength={4} value={year} onChange={change(setYear)} />
      </div>
      <p className="m-0 text-[13px] text-soft">
        Only the court, the case type, the number and the year go to the court's site. No client name does.
      </p>
      {find.error &&
        (status === 404 || status === 502 ? (
          <p role="alert" className="m-0 text-[13px] text-warn">
            {status === 404
              ? "The court shows no case with that number."
              : "The court's site did not answer. Try again later, or fill in the form yourself."}
          </p>
        ) : (
          <ErrorNote error={find.error} />
        ))}
      {find.data && (
        <div className="rounded border border-line p-3 text-[13px]">
          <p className="m-0 font-medium">{find.data.title}</p>
          <p className="m-0 mt-0.5 text-soft">
            {[
              find.data.court,
              find.data.caseNumber,
              find.data.filedOn && `filed on ${find.data.filedOn}`,
              find.data.nextHearing && `next hearing ${find.data.nextHearing}`,
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
          <p className="mt-3 mb-1.5">Whom do we act for?</p>
          <div className="flex flex-wrap gap-2">
            {(["petitioner", "respondent"] as const).map((side) => (
              <Button key={side} quiet onClick={() => onUse(find.data, side)}>
                {partiesOf(find.data, side)[0] ?? `The ${side}`}
              </Button>
            ))}
          </div>
        </div>
      )}
      <div className="flex gap-2">
        {!find.data && (
          <Button disabled={!ready || find.isPending} onClick={() => find.mutate()}>
            {find.isPending ? "Asking the court's site…" : "Find the case"}
          </Button>
        )}
        <Button quiet onClick={onCancel}>
          Back to the form
        </Button>
      </div>
    </div>
  );
}

export const partiesOf = (r: CourtRecord, side: "petitioner" | "respondent") =>
  side === "petitioner" ? r.petitioners : r.respondents;
