import {
  ApiError,
  core,
  type Activity,
  type ActivityKind,
  type Matter,
  read,
  type EthicalWallTarget,
} from "@legalai/api-client";
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useDeferredValue, useState } from "react";
import { called, usePeople } from "./access";
import { ExportButtons } from "./export";
import { Button, Label, ErrorNote, Waiting } from "./ui";

const kinds: Record<ActivityKind, string> = {
  signin: "Signing in",
  use: "Work on matters",
  files: "Files and folders",
  access: "People and access",
  deletions: "Deletion and legal holds",
  library: "Firm library",
  decisions: "Decisions on AI work",
  exports: "Saved files",
};
const box = "mt-1 block w-full rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink";
const day = new Intl.DateTimeFormat("en-IN", { dateStyle: "full", timeZone: "Asia/Kolkata" }),
  time = new Intl.DateTimeFormat("en-IN", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
    timeZone: "Asia/Kolkata",
  });

type Filter = { person?: string; kind?: ActivityKind; from?: string; to?: string; matter?: string };

/** Who did what and when: the whole firm's for an admin, one matter's for its owner. */
export function ActivityLog({ matter }: { matter?: Matter }) {
  const all = usePeople();
  const [f, setF] = useState<Filter>({});
  const [chosen, setChosen] = useState<EthicalWallTarget | null>(null);
  const set = (to: Filter) => setF((old) => Object.fromEntries(Object.entries({ ...old, ...to }).filter(([, v]) => v)));
  const log = useInfiniteQuery<Activity, Error, { pages: Activity[] }, unknown[], number | undefined>({
    queryKey: ["log", matter?.id, f],
    initialPageParam: undefined,
    placeholderData: keepPreviousData,
    queryFn: ({ pageParam: before }) =>
      matter
        ? read(
            core.GET("/v1/matters/{matterId}/activity", {
              params: { path: { matterId: matter.id }, query: { ...f, before } },
            }),
          )
        : read(core.GET("/v1/activity", { params: { query: { ...f, before } } })),
    getNextPageParam: (last) => (last.more ? last.entries.at(-1)?.id : undefined),
  });
  const entries = log.data?.pages.flatMap((p) => p.entries) ?? [];
  const query = new URLSearchParams(f as Record<string, string>).toString();
  const filtered = Object.keys(f).length > 0;
  let last = "";
  return (
    <>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <p className="m-0 max-w-[620px] text-soft">
          {matter
            ? "Who did what on this matter, and when."
            : "Who did what in your firm, and when. It never shows questions, answers, file names or quotes."}
        </p>
        {entries.length > 0 && (
          <ExportButtons
            service="core"
            only="excel"
            path={`${matter ? `/v1/matters/${matter.id}` : "/v1"}/log/export`}
            query={query}
            name={matter ? `${matter.name}, activity` : "Activity log"}
          />
        )}
      </div>
      <div className="mb-5 grid grid-cols-2 gap-3 md:grid-cols-5">
        <label className="block text-[13px] text-soft">
          Person
          <select value={f.person ?? ""} onChange={(e) => set({ person: e.target.value })} className={box}>
            <option value="">Everyone</option>
            {all.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {called(p)}
              </option>
            ))}
          </select>
        </label>
        <label className="block text-[13px] text-soft">
          What
          <select value={f.kind ?? ""} onChange={(e) => set({ kind: e.target.value as ActivityKind })} className={box}>
            <option value="">Everything</option>
            {(Object.keys(kinds) as ActivityKind[])
              .filter((k) => !matter || (k !== "signin" && k !== "library"))
              .map((k) => (
                <option key={k} value={k}>
                  {kinds[k]}
                </option>
              ))}
          </select>
        </label>
        <label className="block text-[13px] text-soft">
          From
          <input
            type="date"
            value={f.from ?? ""}
            max={f.to}
            onChange={(e) => set({ from: e.target.value })}
            className={box}
          />
        </label>
        <label className="block text-[13px] text-soft">
          To
          <input
            type="date"
            value={f.to ?? ""}
            min={f.from}
            onChange={(e) => set({ to: e.target.value })}
            className={box}
          />
        </label>
        {!matter && (
          <MatterFilter
            chosen={chosen}
            onChoose={(m) => {
              setChosen(m);
              set({ matter: m?.matterId });
            }}
          />
        )}
      </div>
      {log.isPending && <Waiting>Loading the log…</Waiting>}
      {log.error && <ErrorNote error={log.error} retry={() => void log.refetch()} />}
      {!log.isPending && !log.error && entries.length === 0 && (
        <p className="text-soft">{filtered ? "Nothing matches." : "Nothing has happened yet."}</p>
      )}
      <ol className="m-0 list-none p-0" aria-busy={log.isPlaceholderData}>
        {entries.map((e) => {
          const at = new Date(e.at),
            today = day.format(at),
            first = today !== last;
          last = today;
          return (
            <li key={e.id}>
              {first && <h3 className="m-0 border-b border-line pt-4 pb-1.5 text-[13px] font-semibold">{today}</h3>}
              <div className="grid grid-cols-[48px_1fr] gap-x-3 border-b border-line py-2 text-[13px] md:grid-cols-[48px_180px_1fr_240px]">
                <time dateTime={e.at} className="text-soft tabular-nums">
                  {time.format(at)}
                </time>
                <span className="truncate font-medium">{e.who}</span>
                <span className="max-md:col-start-2">{e.what}</span>
                {!matter && (
                  <span className="min-w-0 text-soft max-md:col-start-2">
                    {e.restricted ? (
                      <Label>Restricted matter</Label>
                    ) : (
                      <span className="block truncate" title={[e.matter, e.client].filter(Boolean).join(", ")}>
                        {[e.matter, e.client].filter(Boolean).join(", ")}
                      </span>
                    )}
                  </span>
                )}
              </div>
            </li>
          );
        })}
      </ol>
      {log.hasNextPage && (
        <div className="mt-4">
          <Button quiet disabled={log.isFetchingNextPage} onClick={() => void log.fetchNextPage()}>
            {log.isFetchingNextPage ? "Loading…" : "Show older"}
          </Button>
        </div>
      )}
    </>
  );
}

function MatterFilter({
  chosen,
  onChoose,
}: {
  chosen: EthicalWallTarget | null;
  onChoose: (m: EthicalWallTarget | null) => void;
}) {
  const [text, setText] = useState("");
  const name = useDeferredValue(text.trim());
  const found = useQuery<EthicalWallTarget[]>({
    queryKey: ["wall-targets", name],
    enabled: name.length > 1 && !chosen,
    placeholderData: keepPreviousData,
    queryFn: async () => (await read(core.GET("/v1/wall-targets", { params: { query: { name } } }))).targets,
  });
  const matters = found.data?.filter((t) => t.matterId) ?? [];
  if (chosen)
    return (
      <div className="text-[13px] text-soft">
        Matter
        <button
          type="button"
          aria-label={`Stop showing only ${chosen.name}`}
          onClick={() => {
            setText("");
            onChoose(null);
          }}
          className={`${box} flex! cursor-pointer items-center justify-between gap-2 text-left`}
        >
          <span className="truncate">{chosen.name}</span>
          <span aria-hidden="true" className="text-soft">
            ×
          </span>
        </button>
      </div>
    );
  return (
    <div className="relative">
      <label className="block text-[13px] text-soft">
        Matter
        <input
          value={text}
          maxLength={200}
          placeholder="Part of its name"
          onChange={(e) => setText(e.target.value)}
          className={box}
        />
      </label>
      {name.length > 1 && found.data && (
        <ul
          aria-label="Found matters"
          className="absolute right-0 left-0 z-10 m-0 mt-1 max-h-56 list-none overflow-y-auto rounded border border-line bg-page p-0 shadow-lg"
        >
          {matters.length === 0 && <li className="px-2 py-2 text-[13px] text-soft">No matter with that name.</li>}
          {matters.map((t) => (
            <li key={t.matterId}>
              <button
                type="button"
                onClick={() => onChoose(t)}
                className="block w-full cursor-pointer border-0 bg-transparent px-2 py-1.5 text-left text-[13px] text-ink hover:bg-side"
              >
                {t.name}
                <span className="block text-xs text-soft">{t.clientName}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {found.error && !(found.error instanceof ApiError && found.error.status === 400) && (
        <ErrorNote error={found.error} />
      )}
    </div>
  );
}
