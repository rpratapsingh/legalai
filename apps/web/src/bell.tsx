import { agents, type Me, type News, read, type WaitingList } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, type LinkProps } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { useMatters, useWaiting } from "./data";
import { useDeletions } from "./deletions";
import { day } from "./format";
import { toDecide, useLibrary } from "./library";
import { Bell as BellIcon, Eyebrow, ErrorNote, Waiting, X } from "./ui";

const words: Record<News["kind"], { done: string; failed: string }> = {
  task: { done: "The answer is ready", failed: "The work couldn't be finished" },
  table: { done: "The table is filled", failed: "The table couldn't be finished" },
  contract_review: { done: "The contract is reviewed", failed: "The contract review couldn't be finished" },
  draft: { done: "The draft is written", failed: "The draft couldn't be finished" },
  problems: { done: "The search for problems is done", failed: "The search for problems couldn't be finished" },
  chronology: { done: "The chronology is ready", failed: "The chronology couldn't be finished" },
  case_summary: { done: "The case summary is ready", failed: "The case summary couldn't be finished" },
  paper: { done: "A missing paper came in", failed: "" },
};

/** Where a line of news leads. */
export function leadsTo(n: Pick<News, "kind" | "id" | "matterId">): Pick<LinkProps, "to" | "params"> {
  const matterId = n.matterId;
  switch (n.kind) {
    case "task":
      return { to: "/matters/$matterId/threads/$threadId", params: { matterId, threadId: n.id } };
    case "table":
      return { to: "/matters/$matterId/tables/$tableId", params: { matterId, tableId: n.id } };
    case "contract_review":
      return { to: "/matters/$matterId/contract-reviews/$reviewId", params: { matterId, reviewId: n.id } };
    case "draft":
      return { to: "/matters/$matterId/drafts/$draftId", params: { matterId, draftId: n.id } };
    case "problems":
      return { to: "/matters/$matterId/findings", params: { matterId } };
    case "chronology":
      return { to: "/matters/$matterId/dates", params: { matterId } };
    case "paper":
      return { to: "/matters/$matterId/requisitions", params: { matterId } };
    default:
      return { to: "/matters/$matterId", params: { matterId } };
  }
}

const line = "block border-t border-line px-4 py-2.5 text-[13px] text-ink no-underline hover:bg-side";
const unseen = (w: WaitingList | undefined, until: string) =>
  (w?.news ?? []).filter((n) => Date.parse(n.at) > Date.parse(until));

/** What waits for this person, and what has finished since they last looked. */
export function Bell({ me }: { me: Me }) {
  const cache = useQueryClient();
  const waiting = useWaiting();
  const matters = useMatters();
  const library = useLibrary(me.isLibraryApprover);
  const deletions = useDeletions(me.isAdmin);
  const [open, setOpen] = useState(false);
  const [before, setBefore] = useState(""); // what was seen before this look
  const button = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLElement>(null);
  const w = waiting.data;
  const suggestions = me.isLibraryApprover ? (library.data?.filter(toDecide).length ?? 0) : 0;
  const requests = me.isAdmin
    ? (deletions.data?.deletions.filter((d) => d.state === "asked" && !d.mine).length ?? 0)
    : 0;
  const decide = (w?.tasks?.length ?? 0) + (w?.chronologyRuns?.length ?? 0) + suggestions + requests;
  const fresh = unseen(w, w?.seenUntil ?? "").length;
  const total = decide + fresh;

  const see = useMutation({
    mutationFn: (until: string) => read(agents.POST("/v1/waiting/seen", { body: { until } })),
    onSuccess: (_, until) => cache.setQueryData<WaitingList>(["waiting"], (was) => was && { ...was, seenUntil: until }),
  });
  const show = () => {
    setBefore(w?.seenUntil ?? "");
    setOpen(true);
    const newest = w?.news?.[0]?.at;
    if (newest && fresh > 0) see.mutate(newest);
  };
  const close = () => {
    setOpen(false);
    button.current?.focus();
  };
  useEffect(() => {
    if (!open) return;
    box.current?.focus();
    const away = (e: MouseEvent) => {
      const at = e.target as Node;
      if (!box.current?.contains(at) && !button.current?.contains(at)) setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);
  const name = (matterId: string) => matters.data?.find((m) => m.id === matterId)?.name;
  const isNew = new Set(unseen(w, before).map((n) => n.kind + n.id + n.at));
  return (
    <>
      <button
        ref={button}
        type="button"
        aria-expanded={open}
        aria-label={total > 0 ? `Waiting for you: ${total}` : "Waiting for you: nothing"}
        onClick={() => (open ? close() : show())}
        className="relative cursor-pointer rounded border-0 bg-transparent p-1.5 text-soft hover:bg-side hover:text-ink"
      >
        <BellIcon size={16} aria-hidden />
        {total > 0 && (
          <span
            aria-hidden="true"
            className="absolute -top-0.5 -right-1 min-w-4 rounded-full bg-act px-1 text-center text-[10px] leading-4 font-semibold text-on-act"
          >
            {total > 99 ? "99+" : total}
          </span>
        )}
      </button>
      {open && (
        <section
          ref={box}
          tabIndex={-1}
          aria-label="Waiting for you"
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            e.stopPropagation();
            close();
          }}
          onClick={(e) => {
            if ((e.target as Element).closest("a")) setOpen(false);
          }}
          className="fixed top-12 right-2 z-40 flex max-h-[75vh] w-[360px] max-w-[calc(100vw-16px)] flex-col rounded border border-line bg-page font-normal shadow-lg outline-none md:top-12 md:right-auto md:left-2"
        >
          <div className="flex items-center justify-between py-2 pr-2 pl-4">
            <h2 className="m-0 text-sm font-semibold">Waiting for you</h2>
            <button
              type="button"
              aria-label="Close"
              onClick={close}
              className="cursor-pointer rounded border-0 bg-transparent p-1.5 text-soft hover:bg-side"
            >
              <X size={14} aria-hidden />
            </button>
          </div>
          <div className="min-h-0 overflow-y-auto">
            {waiting.isPending && (
              <div className="px-4 pb-3">
                <Waiting>Checking…</Waiting>
              </div>
            )}
            {waiting.error && (
              <div className="px-4">
                <ErrorNote error={waiting.error} retry={() => void waiting.refetch()} />
              </div>
            )}
            {w && decide === 0 && <p className="m-0 px-4 pb-3 text-[13px] text-soft">Nothing needs your decision.</p>}
            <ul className="m-0 list-none p-0">
              {w?.tasks?.map((t) => (
                <li key={t.id}>
                  <Link
                    to="/matters/$matterId/threads/$threadId"
                    params={{ matterId: t.matterId, threadId: t.threadId }}
                    className={line}
                  >
                    <span className="line-clamp-2">{t.question}</span>
                    <span className="block truncate text-soft">{name(t.matterId)}</span>
                  </Link>
                </li>
              ))}
              {w?.chronologyRuns?.map((r) => (
                <li key={r.id}>
                  <Link to="/matters/$matterId/dates" params={{ matterId: r.matterId }} className={line}>
                    Agree the plan for the chronology
                    <span className="block truncate text-soft">{name(r.matterId)}</span>
                  </Link>
                </li>
              ))}
              {suggestions > 0 && (
                <li>
                  <Link to="/library" className={line}>
                    {suggestions} firm library {suggestions === 1 ? "suggestion" : "suggestions"} to decide
                  </Link>
                </li>
              )}
              {requests > 0 && (
                <li>
                  <Link to="/control" className={line}>
                    {requests} {requests === 1 ? "request" : "requests"} to delete a matter
                  </Link>
                </li>
              )}
            </ul>
            {!!w?.news?.length && (
              <>
                <Eyebrow className="px-4 pt-4 pb-1.5">Finished lately</Eyebrow>
                <ul className="m-0 list-none p-0">
                  {w.news.map((n) => (
                    <li key={n.kind + n.id + n.at}>
                      <Link {...leadsTo(n)} className={line}>
                        <span className="flex items-baseline justify-between gap-3">
                          <span className={isNew.has(n.kind + n.id + n.at) ? "font-semibold" : ""}>
                            {isNew.has(n.kind + n.id + n.at) && <span className="sr-only">New: </span>}
                            {n.failed ? words[n.kind].failed : words[n.kind].done}
                          </span>
                          <span className="shrink-0 text-xs text-soft">{day(n.at)}</span>
                        </span>
                        <span className="block truncate text-soft">
                          {[n.title, name(n.matterId)].filter(Boolean).join(" · ")}
                        </span>
                      </Link>
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
        </section>
      )}
    </>
  );
}
