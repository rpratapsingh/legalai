import type { Matter, WorkItem } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Dates, DateChecks } from "./chronology";
import { canEdit, useThreads, useWaiting, useWork, waitsIn } from "./data";
import { Dashboard } from "./dashboard";
import { CaseFacts } from "./facts";
import { MatterFiles } from "./files";
import { Contracts, ContractView } from "./contracts";
import { Drafts, DraftView } from "./drafts";
import { day, kinds } from "./format";
import { MatterPeople } from "./access";
import { ActivityLog } from "./log";
import { mayReadRecord, ModelRecord } from "./records";
import { Problems } from "./problems";
import { Requisitions } from "./requisitions";
import { Review } from "./review";
import { Page } from "./shell";
import { Tables, TableView } from "./tables";
import { took } from "./task";
import { AskBox, useAsk } from "./ask";
import { matterQuery, ThreadView } from "./thread";
import { WrittenDocumentView } from "./writtendocuments";
import { Dot, Label, type Look, ErrorNote, SquarePen, Waiting } from "./ui";

const useMatterId = () => useParams({ strict: false }).matterId ?? "";
const about = (p: Matter) =>
  [kinds[p.kind], p.opposingParty && `against ${p.opposingParty}`, p.court, p.caseNumber].filter(Boolean).join(" · ");

/** A matter's title and tabs. An open thread has a header of its own. */
export function MatterLayout() {
  const matterId = useMatterId();
  const { threadId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(matterId));
  const waiting = useWaiting();
  const tabRow = useRef<HTMLElement>(null);
  const { pathname } = useLocation();
  // On a narrow screen the open tab may be out of sight.
  useEffect(() => {
    tabRow.current?.querySelector('[aria-current="page"]')?.scrollIntoView?.({ block: "nearest", inline: "center" });
  }, [pathname, matter.isSuccess]);
  if (matter.isPending)
    return (
      <Page>
        <Waiting>Opening the matter…</Waiting>
      </Page>
    );
  if (matter.error)
    return (
      <Page>
        <ErrorNote error={matter.error} />
      </Page>
    );
  if (threadId) return <Outlet />;
  const p = matter.data;
  const waits = waitsIn(waiting.data, matterId);
  const tabs = [
    ["/matters/$matterId", "Dashboard"],
    ["/matters/$matterId/facts", "Case facts"],
    ["/matters/$matterId/review", "Review"],
    ["/matters/$matterId/requisitions", "Requisitions"],
    ["/matters/$matterId/threads", "Threads"],
    ["/matters/$matterId/work", "Work"],
    ["/matters/$matterId/tables", "Tables"],
    ["/matters/$matterId/drafts", "Drafts"],
    ["/matters/$matterId/contract-reviews", "Contract reviews"],
    ["/matters/$matterId/findings", "Findings"],
    ["/matters/$matterId/files", "Files"],
    ["/matters/$matterId/dates", "Dates"],
    ["/matters/$matterId/people", "People"],
    ...(p.role === "owner" ? ([["/matters/$matterId/activity", "Activity"]] as const) : []),
    ...(mayReadRecord(p) ? ([["/matters/$matterId/record", "AI record"]] as const) : []),
  ] as const;
  return (
    <>
      <header className="px-5 pt-6 md:px-9">
        <div className="mx-auto max-w-[960px]">
          <p className="m-0 text-[13px]">
            <Link
              to="/clients/$clientId"
              params={{ clientId: p.clientId }}
              className="text-soft no-underline hover:underline"
            >
              {p.clientName}
            </Link>
          </p>
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <h1 className="m-0 flex items-center gap-2 text-2xl font-semibold tracking-tight">
                {p.name}
                {p.status !== "active" && <Label>Closed</Label>}
              </h1>
              <p className="m-0 mt-0.5 text-soft">{about(p)}</p>
            </div>
            {canEdit(p) && (
              <Link
                to="/new"
                search={{ matter: p.id }}
                className="inline-flex shrink-0 items-center gap-1.5 rounded bg-act px-3 py-1.5 text-[13px] font-medium text-on-act no-underline hover:opacity-85"
              >
                <SquarePen size={14} aria-hidden />
                New thread
              </Link>
            )}
          </div>
          <nav
            ref={tabRow}
            aria-label="Matter"
            className="mt-4 flex gap-5 overflow-x-auto overflow-y-hidden border-b border-line"
          >
            {tabs.map(([to, name]) => (
              <Link
                key={to}
                to={to}
                params={{ matterId }}
                activeOptions={{ exact: to === "/matters/$matterId" }}
                className="-mb-px flex shrink-0 items-center gap-1.5 border-b-2 border-transparent pb-2 text-soft no-underline hover:text-ink"
                activeProps={{ className: "border-b-accent! font-medium text-ink!" }}
              >
                {name}
                {(name === "Dates" ? waits.dates : name === "Threads" && waits.threads) && <Dot>Waiting for you</Dot>}
              </Link>
            ))}
          </nav>
        </div>
      </header>
      <Outlet />
    </>
  );
}

export function DashboardTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Dashboard key={matter.data.id} matter={matter.data} />}</Page>;
}
export function FactsTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <CaseFacts key={matter.data.id} matter={matter.data} />}</Page>;
}
export function ReviewTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Review key={matter.data.id} matter={matter.data} />}</Page>;
}
export function RequisitionsTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Requisitions key={matter.data.id} matter={matter.data} />}</Page>;
}
export function FilesTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <MatterFiles matter={matter.data} />}</Page>;
}
export function DatesTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data ? <Dates key={matter.data.id} matter={matter.data} /> : null;
}
export function RecordTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  const { work } = useSearch({ strict: false }) as { work?: string };
  return (
    <Page>
      {matter.data && <ModelRecord key={`${matter.data.id} ${work ?? ""}`} matter={matter.data} work={work} />}
    </Page>
  );
}
export function ActivityTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <ActivityLog key={matter.data.id} matter={matter.data} />}</Page>;
}
export function PeopleTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <MatterPeople key={matter.data.id} matter={matter.data} />}</Page>;
}
export function TablesTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Tables key={matter.data.id} matter={matter.data} />}</Page>;
}
export function TablePage() {
  const { tableId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data && tableId ? <TableView key={tableId} matter={matter.data} tableId={tableId} /> : null;
}
export function DraftsTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Drafts key={matter.data.id} matter={matter.data} />}</Page>;
}
export function DraftPage() {
  const { draftId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data && draftId ? <DraftView key={draftId} matter={matter.data} draftId={draftId} /> : null;
}
export function WrittenDocumentPage() {
  const { documentId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data && documentId ? (
    <div className="flex min-h-0 flex-1">
      <WrittenDocumentView key={documentId} as="page" matter={matter.data} documentId={documentId} />
    </div>
  ) : null;
}
export function ContractsTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  return <Page>{matter.data && <Contracts key={matter.data.id} matter={matter.data} />}</Page>;
}
export function ContractPage() {
  const { reviewId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data && reviewId ? <ContractView key={reviewId} matter={matter.data} reviewId={reviewId} /> : null;
}
export function FindingsTab() {
  const matter = useQuery(matterQuery(useMatterId()));
  const [dates, setDates] = useState(false);
  if (!matter.data) return null;
  const switcher = (
    <div role="group" aria-label="What to show" className="mb-5 flex gap-1">
      {[false, true].map((d) => (
        <button
          key={String(d)}
          type="button"
          aria-pressed={d === dates}
          onClick={() => setDates(d)}
          className={`cursor-pointer rounded border px-2.5 py-1 text-[13px] ${d === dates ? "border-ink bg-page font-medium text-ink" : "border-line bg-page text-soft hover:bg-side"}`}
        >
          {d ? "Dates to check" : "Problems"}
        </button>
      ))}
    </div>
  );
  return dates ? (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="px-5 pt-7 md:px-9">
        <div className="mx-auto max-w-[960px]">{switcher}</div>
      </div>
      <DateChecks key={matter.data.id} matter={matter.data} />
    </div>
  ) : (
    <Problems key={matter.data.id} matter={matter.data} switcher={switcher} />
  );
}

const ended: Record<WorkItem["status"], { text: string; look: Look }> = {
  working: { text: "Working", look: "open" },
  waiting: { text: "Waiting for you", look: "warn" },
  answered: { text: "Answered", look: "ok" },
  nothing_found: { text: "Nothing found", look: "plain" },
  refused: { text: "Not done", look: "plain" },
  needs_confirmation: { text: "Not started", look: "plain" },
  stopped: { text: "Stopped", look: "plain" },
  failed: { text: "Not finished", look: "gap" },
};

/** Everything the agent has worked through in this matter. */
export function WorkTab() {
  const matterId = useMatterId();
  const work = useWork(matterId);
  return (
    <Page>
      <h2 className="sr-only">Work</h2>
      {work.isPending && <Waiting>Loading work…</Waiting>}
      {work.error && <ErrorNote error={work.error} retry={() => void work.refetch()} />}
      {work.data?.length === 0 && (
        <p className="text-soft">
          Nothing yet. Choose “Work through it” when you ask, and the agent's work will be listed here.
        </p>
      )}
      {!!work.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {work.data.map((w) => (
            <li key={w.id}>
              <Link
                to="/matters/$matterId/threads/$threadId"
                params={{ matterId, threadId: w.threadId }}
                className="flex items-start justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
              >
                <span className="min-w-0">
                  <span className="block truncate">{w.text}</span>
                  <span className="text-[13px] text-soft">
                    {day(w.createdAt)} · {took(w.seconds)} · {w.steps} {w.steps === 1 ? "step" : "steps"}
                    {w.parts > 0 && ` · ${w.partsOver} of ${w.parts} parts read`}
                  </span>
                </span>
                <Label look={ended[w.status].look}>{ended[w.status].text}</Label>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Page>
  );
}

export function ThreadsTab() {
  const matterId = useMatterId();
  const go = useNavigate();
  const matter = useQuery(matterQuery(matterId));
  const threads = useThreads(matterId);
  const ask = useAsk(
    matterId,
    undefined,
    (threadId, sentTo = matterId) =>
      void go({ to: "/matters/$matterId/threads/$threadId", params: { matterId: sentTo, threadId } }),
  );
  const p = matter.data;
  return (
    <Page>
      {p && canEdit(p) && (
        <div className="mb-7">
          <AskBox
            mayAdd
            matter={p}
            label={`Ask about ${p.name}`}
            busy={ask.isPending}
            error={ask.error}
            onAsk={(asked) => ask.mutateAsync(asked)}
          />
        </div>
      )}
      {threads.isPending && <Waiting>Loading threads…</Waiting>}
      {threads.error && <ErrorNote error={threads.error} retry={() => void threads.refetch()} />}
      {threads.data?.length === 0 && <p className="text-soft">Your questions and their answers will be kept here.</p>}
      {!!threads.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {threads.data.map((t) => (
            <li key={t.id}>
              <Link
                to="/matters/$matterId/threads/$threadId"
                params={{ matterId, threadId: t.id }}
                className="flex justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
              >
                <span className="truncate">{t.title}</span>
                <span className="shrink-0 text-[13px] text-soft">{day(t.createdAt)}</span>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Page>
  );
}

export function ThreadPage() {
  const { threadId } = useParams({ strict: false });
  const matter = useQuery(matterQuery(useMatterId()));
  return matter.data && threadId ? <ThreadView key={threadId} matter={matter.data} threadId={threadId} /> : null;
}
