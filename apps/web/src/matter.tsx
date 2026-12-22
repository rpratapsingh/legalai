import type { Project, WorkItem } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, Outlet, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Dates, Findings } from "./chronology";
import { canEdit, useThreads, useWaiting, useWork, waitsIn } from "./data";
import { Documents } from "./documents";
import { Contracts, ContractView } from "./contracts";
import { Drafts, DraftView } from "./drafts";
import { day, kinds } from "./format";
import { MatterPeople } from "./access";
import { ActivityLog } from "./log";
import { mayReadRecord, ModelRecord } from "./records";
import { Issues } from "./issues";
import { Memory } from "./memory";
import { Page } from "./shell";
import { Tables, TableView } from "./tables";
import { took } from "./task";
import { AskBox, projectQuery, ThreadView, useAsk } from "./thread";
import { Dot, Label, type Look, Problem, SquarePen, Waiting } from "./ui";

const useProjectId = () => useParams({ strict: false }).projectId ?? "";
const about = (p: Project) =>
  [kinds[p.kind], p.opposingParty && `against ${p.opposingParty}`, p.court, p.caseNumber].filter(Boolean).join(" · ");

/** A matter's title and tabs. An open thread has a header of its own. */
export function MatterLayout() {
  const projectId = useProjectId();
  const { threadId } = useParams({ strict: false });
  const project = useQuery(projectQuery(projectId));
  const waiting = useWaiting();
  if (project.isPending)
    return (
      <Page>
        <Waiting>Opening the matter…</Waiting>
      </Page>
    );
  if (project.error)
    return (
      <Page>
        <Problem error={project.error} />
      </Page>
    );
  if (threadId) return <Outlet />;
  const p = project.data;
  const waits = waitsIn(waiting.data, projectId);
  const tabs = [
    ["/projects/$projectId", "Threads"],
    ["/projects/$projectId/work", "Work"],
    ["/projects/$projectId/tables", "Tables"],
    ["/projects/$projectId/drafts", "Drafts"],
    ["/projects/$projectId/contracts", "Contracts"],
    ["/projects/$projectId/findings", "Findings"],
    ["/projects/$projectId/documents", "Documents"],
    ["/projects/$projectId/dates", "Dates"],
    ["/projects/$projectId/memory", "Memory"],
    ["/projects/$projectId/people", "People"],
    ...(p.role === "owner" ? ([["/projects/$projectId/activity", "Activity"]] as const) : []),
    ...(mayReadRecord(p) ? ([["/projects/$projectId/record", "AI record"]] as const) : []),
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
          <nav aria-label="Matter" className="mt-4 flex gap-5 overflow-x-auto overflow-y-hidden border-b border-line">
            {tabs.map(([to, name]) => (
              <Link
                key={to}
                to={to}
                params={{ projectId }}
                activeOptions={{ exact: to === "/projects/$projectId" }}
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

export function DocumentsTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <Documents project={project.data} />}</Page>;
}
export function DatesTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return project.data ? <Dates key={project.data.id} project={project.data} /> : null;
}
export function RecordTab() {
  const project = useQuery(projectQuery(useProjectId()));
  const { work } = useSearch({ strict: false }) as { work?: string };
  return (
    <Page>
      {project.data && <ModelRecord key={`${project.data.id} ${work ?? ""}`} project={project.data} work={work} />}
    </Page>
  );
}
export function ActivityTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <ActivityLog key={project.data.id} project={project.data} />}</Page>;
}
export function PeopleTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <MatterPeople key={project.data.id} project={project.data} />}</Page>;
}
export function MemoryTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <Memory key={project.data.id} project={project.data} />}</Page>;
}
export function TablesTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <Tables key={project.data.id} project={project.data} />}</Page>;
}
export function TablePage() {
  const { tableId } = useParams({ strict: false });
  const project = useQuery(projectQuery(useProjectId()));
  return project.data && tableId ? <TableView key={tableId} project={project.data} tableId={tableId} /> : null;
}
export function DraftsTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <Drafts key={project.data.id} project={project.data} />}</Page>;
}
export function DraftPage() {
  const { draftId } = useParams({ strict: false });
  const project = useQuery(projectQuery(useProjectId()));
  return project.data && draftId ? <DraftView key={draftId} project={project.data} draftId={draftId} /> : null;
}
export function ContractsTab() {
  const project = useQuery(projectQuery(useProjectId()));
  return <Page>{project.data && <Contracts key={project.data.id} project={project.data} />}</Page>;
}
export function ContractPage() {
  const { reviewId } = useParams({ strict: false });
  const project = useQuery(projectQuery(useProjectId()));
  return project.data && reviewId ? <ContractView key={reviewId} project={project.data} reviewId={reviewId} /> : null;
}
export function FindingsTab() {
  const project = useQuery(projectQuery(useProjectId()));
  const [dates, setDates] = useState(false);
  if (!project.data) return null;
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
      <Findings key={project.data.id} project={project.data} />
    </div>
  ) : (
    <Issues key={project.data.id} project={project.data} switcher={switcher} />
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
  const projectId = useProjectId();
  const work = useWork(projectId);
  return (
    <Page>
      <h2 className="sr-only">Work</h2>
      {work.isPending && <Waiting>Loading work…</Waiting>}
      {work.error && <Problem error={work.error} retry={() => void work.refetch()} />}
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
                to="/projects/$projectId/threads/$threadId"
                params={{ projectId, threadId: w.threadId }}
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
  const projectId = useProjectId();
  const go = useNavigate();
  const project = useQuery(projectQuery(projectId));
  const threads = useThreads(projectId);
  const ask = useAsk(
    projectId,
    undefined,
    (threadId) => void go({ to: "/projects/$projectId/threads/$threadId", params: { projectId, threadId } }),
  );
  const p = project.data;
  return (
    <Page>
      {p && canEdit(p) && (
        <div className="mb-7">
          <AskBox
            project={p}
            label={`Ask about ${p.name}`}
            busy={ask.isPending}
            error={ask.error}
            onAsk={(text, lookIn, work) => ask.mutateAsync({ text, lookIn, work })}
          />
        </div>
      )}
      {threads.isPending && <Waiting>Loading threads…</Waiting>}
      {threads.error && <Problem error={threads.error} retry={() => void threads.refetch()} />}
      {threads.data?.length === 0 && <p className="text-soft">Your questions and their answers will be kept here.</p>}
      {!!threads.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {threads.data.map((t) => (
            <li key={t.id}>
              <Link
                to="/projects/$projectId/threads/$threadId"
                params={{ projectId, threadId: t.id }}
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
  const project = useQuery(projectQuery(useProjectId()));
  return project.data && threadId ? <ThreadView key={threadId} project={project.data} threadId={threadId} /> : null;
}
