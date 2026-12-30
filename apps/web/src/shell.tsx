import { core, type Me, type Matter, read } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { Bell } from "./bell";
import { recent, useClients, useMatters, useMyThreads, useThreads, useWaiting, waitsIn } from "./data";
import { applyTheme, savedTheme, type Theme } from "./theme";
import { LibraryWaits } from "./library";
import { SearchBox, ThreadLink } from "./search";
import {
  BookOpen,
  Button,
  ChevronDown,
  ChevronRight,
  Dot,
  Eyebrow,
  LayoutGrid,
  Mark,
  Menu,
  MessagesSquare,
  ErrorNote,
  Search,
  Settings,
  SquarePen,
  Waiting,
} from "./ui";

export const Page = ({ children }: { children: ReactNode }) => (
  <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9">
    <div className="mx-auto max-w-[960px]">{children}</div>
  </main>
);

const row =
  "flex items-center gap-2.5 border-l-2 border-transparent py-1.5 pr-3 pl-3 text-[13px] text-ink no-underline hover:bg-side";
const here = { className: "border-l-accent! bg-side font-medium" };

/** The sidebar, and on a narrow screen the button that opens it. */
export function Shell({ me, children }: { me: Me; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [searching, setSearching] = useState(false);
  const from = useRef<Element | null>(null); // where the person was before the search
  const begin = () => {
    from.current = document.activeElement;
    setSearching(true);
  };
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== "k" || !(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey) return;
      e.preventDefault();
      if (!searching) begin();
    };
    document.addEventListener("keydown", keys);
    return () => document.removeEventListener("keydown", keys);
  }, [searching]);
  useEffect(() => {
    if (searching || !from.current) return;
    if (from.current instanceof HTMLElement) from.current.focus();
    from.current = null;
  }, [searching]);
  const search = () => {
    setOpen(false);
    begin();
  };
  return (
    <>
      {/* While the search is open nothing behind it can be reached, by Tab either. */}
      <div inert={searching} className="flex h-dvh max-md:flex-col">
        <div className="flex items-center gap-2 border-b border-line px-3 py-2 md:hidden">
          <Button quiet aria-expanded={open} onClick={() => setOpen(!open)}>
            <Menu size={15} aria-hidden /> Menu
          </Button>
          <Mark />
          <span className="flex-1 font-semibold">legalAI</span>
          <button
            type="button"
            aria-label="Search"
            onClick={search}
            className="cursor-pointer rounded border-0 bg-transparent p-1.5 text-soft hover:bg-side"
          >
            <Search size={16} aria-hidden />
          </button>
          <Bell me={me} />
        </div>
        <div
          className={`${open ? "max-md:flex" : "max-md:hidden"} flex max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-30 max-md:bg-page max-md:shadow-lg`}
          onClick={(e) => {
            if ((e.target as Element).closest("a")) setOpen(false);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") setOpen(false);
          }}
        >
          <Sidebar me={me} onSearch={search} />
        </div>
        {open && (
          <div aria-hidden="true" className="fixed inset-0 z-20 bg-black/30 md:hidden" onClick={() => setOpen(false)} />
        )}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col">{children}</div>
      </div>
      {searching && <SearchBox onClose={() => setSearching(false)} />}
    </>
  );
}

export function Sidebar({ me, onSearch }: { me: Me; onSearch: () => void }) {
  const clients = useClients();
  const matters = useMatters();
  const waiting = useWaiting();
  const { matterId } = useParams({ strict: false });
  const total = clients.data?.length ?? 0;
  return (
    <nav aria-label="Main" className="flex w-[236px] shrink-0 flex-col border-r border-line">
      <div className="flex items-center justify-between pr-3">
        <Link
          to="/"
          className="flex items-center gap-2.5 px-3.5 py-3.5 text-[15px] font-semibold text-ink no-underline"
        >
          <Mark />
          legalAI
        </Link>
        <span className="max-md:hidden">
          <Bell me={me} />
        </span>
      </div>
      <div className="border-t border-line pt-2.5">
        <button
          type="button"
          onClick={onSearch}
          className={`${row} w-full cursor-pointer border-y-0 border-r-0 bg-transparent text-left`}
        >
          <Search size={15} aria-hidden className="text-soft" />
          <span className="flex-1">Search</span>
          <kbd className="text-xs text-soft max-md:hidden">⌘K</kbd>
        </button>
        <Link
          to="/new"
          search={matterId ? { matter: matterId } : {}}
          className={row}
          activeProps={here}
          activeOptions={{ includeSearch: false }}
        >
          <SquarePen size={15} aria-hidden className="text-soft" />
          New thread
        </Link>
        <Link to="/" className={row} activeProps={here} activeOptions={{ exact: true }}>
          <LayoutGrid size={15} aria-hidden className="text-soft" />
          <span className="flex-1">Workspaces</span>
          {total > 0 && (
            <span className="text-xs text-soft">
              {total}
              <span className="sr-only"> clients</span>
            </span>
          )}
        </Link>
        <Link to="/threads" className={row} activeProps={here} activeOptions={{ exact: true }}>
          <MessagesSquare size={15} aria-hidden className="text-soft" />
          My threads
        </Link>
        <Link to="/library" className={row} activeProps={here}>
          <BookOpen size={15} aria-hidden className="text-soft" />
          <span className="flex-1">Firm library</span>
          {me.isLibraryApprover && <LibraryWaits />}
        </Link>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto pb-3">
        <Eyebrow className="px-3.5 pt-5 pb-1.5">Recent matters</Eyebrow>
        {matters.isPending && (
          <div className="px-3.5">
            <Waiting>Loading…</Waiting>
          </div>
        )}
        {matters.error && (
          <div className="px-3">
            <ErrorNote error={matters.error} retry={() => void matters.refetch()} />
          </div>
        )}
        {matters.data?.length === 0 && <p className="m-0 px-3.5 text-[13px] text-soft">None yet.</p>}
        <ul className="m-0 list-none p-0">
          {recent(matters.data ?? [], matterId).map((p) => (
            <MatterRow
              key={p.id}
              p={p}
              open={p.id === matterId}
              waits={Object.values(waitsIn(waiting.data, p.id)).some(Boolean)}
            />
          ))}
        </ul>
        <Pinned />
      </div>
      {me.isAdmin && (
        <div className="border-t border-line py-1.5">
          <Link to="/control" className={row} activeProps={here}>
            <Settings size={15} aria-hidden className="text-soft" />
            Control center
          </Link>
        </div>
      )}
      <Person me={me}>
        <Link to="/settings" className="text-ink underline decoration-line underline-offset-2">
          Settings
        </Link>
        <Link to="/skills" className="text-ink underline decoration-line underline-offset-2">
          My skills
        </Link>
      </Person>
    </nav>
  );
}

function MatterRow({ p, open, waits }: { p: Matter; open: boolean; waits: boolean }) {
  const { threadId } = useParams({ strict: false });
  const Arrow = open ? ChevronDown : ChevronRight;
  return (
    <li>
      {/* The bar marks one place only: the open thread, or the matter when none is open. */}
      <Link
        to="/matters/$matterId"
        params={{ matterId: p.id }}
        className={`${row} ${open ? "font-medium" : ""} ${open && !threadId ? "border-l-accent! bg-side" : ""}`}
      >
        <Arrow size={13} aria-hidden className="shrink-0 text-soft" />
        <span className="min-w-0 flex-1 truncate">{p.name}</span>
        <span
          title={p.clientName}
          className="max-w-[76px] shrink-0 truncate rounded bg-side px-1.5 py-0.5 text-[11px] text-soft"
        >
          <span className="sr-only">Client: </span>
          {p.clientName}
        </span>
        {waits && <Dot>Waiting for you</Dot>}
      </Link>
      {open && <Threads matterId={p.id} threadId={threadId} />}
    </li>
  );
}

/** The threads with a star, wherever they are. */
function Pinned() {
  const pinned = useMyThreads().data?.filter((t) => t.pinned) ?? [];
  if (pinned.length === 0) return null;
  return (
    <>
      <Eyebrow className="px-3.5 pt-5 pb-1.5">Pinned threads</Eyebrow>
      <ul className="m-0 list-none p-0">
        {pinned.map((t) => (
          <li key={t.id}>
            <ThreadLink
              thread={t}
              title={t.title}
              className="block truncate border-l-2 border-transparent py-1 pr-3 pl-3 text-[13px] text-soft no-underline hover:bg-side"
              activeProps={{ className: "bg-side font-medium text-ink!" }}
            >
              {t.title}
            </ThreadLink>
          </li>
        ))}
      </ul>
    </>
  );
}

function Threads({ matterId, threadId }: { matterId: string; threadId?: string }) {
  const threads = useThreads(matterId);
  if (!threads.data?.length) return null;
  return (
    <ul className="m-0 list-none p-0">
      {recent(threads.data, threadId, 8).map((t) => (
        <li key={t.id}>
          <Link
            to="/matters/$matterId/threads/$threadId"
            params={{ matterId, threadId: t.id }}
            title={t.title}
            className="block truncate border-l-2 border-transparent py-1 pr-3 pl-[34px] text-[13px] text-soft no-underline hover:bg-side"
            activeProps={{ className: "border-l-accent! bg-side font-medium text-ink!" }}
          >
            {t.title}
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** The account menu. A law reviewer sees it too, who has no preferences and no other page. */
export function Person({ me, children }: { me: Me; children?: ReactNode }) {
  const queries = useQueryClient();
  const [theme, setTheme] = useState<Theme>(savedTheme);
  const out = useMutation({
    mutationFn: () => read(core.POST("/v1/auth/logout" as never)),
    onSuccess: () => {
      queries.clear();
      window.location.assign("/");
    },
  });
  const name = me.email.split("@")[0] ?? me.email;
  const other: Theme = theme === "dark" ? "light" : "dark";
  return (
    <details className="group border-t border-line">
      <summary
        aria-label={`Your account: ${me.email}`}
        className="flex cursor-pointer list-none items-center gap-2.5 px-3.5 py-3 hover:bg-side [&::-webkit-details-marker]:hidden"
      >
        <span
          aria-hidden="true"
          className="flex size-7 shrink-0 items-center justify-center rounded-full bg-side text-xs font-semibold uppercase"
        >
          {name[0]}
        </span>
        <span className="min-w-0 text-[13px] leading-tight">
          <span className="block truncate font-medium capitalize">{name}</span>
          <span className="block truncate text-xs text-soft">{me.firm}</span>
        </span>
      </summary>
      <div className="flex flex-col items-start gap-2 px-3.5 pb-3 text-[13px]">
        <span className="max-w-full truncate text-soft">{me.email}</span>
        <div className="flex flex-col items-start gap-2">
          {children}
          <Button
            quiet
            onClick={() => {
              applyTheme(other);
              setTheme(other);
            }}
          >
            Use {other} colours
          </Button>
          <Button quiet disabled={out.isPending} onClick={() => out.mutate()}>
            Sign out
          </Button>
        </div>
        {out.error && <ErrorNote error={out.error} />}
      </div>
    </details>
  );
}
