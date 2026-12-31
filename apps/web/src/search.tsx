import { core, type Found, type ListedThread, read, research } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type KeyboardEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { useMatters } from "./data";
import { Eyebrow, ErrorNote, Search as SearchIcon, Waiting } from "./ui";

const hit = "block rounded px-3 py-2 text-[13px] text-ink no-underline outline-none hover:bg-side focus:bg-side";

/** One search over the matters, threads and files this person can open. */
export function SearchBox({ onClose }: { onClose: () => void }) {
  const [text, setText] = useState("");
  const [words, setWords] = useState(""); // what was typed, once the typing pauses
  const box = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  useEffect(() => {
    const wait = setTimeout(() => setWords(text.trim()), 250);
    return () => clearTimeout(wait);
  }, [text]);
  const wanted = words.length >= 2;
  const found = useQuery<Found>({
    enabled: wanted,
    gcTime: 0, // access can change, so nothing found is kept
    queryKey: ["search", "matters", words],
    queryFn: () => read(core.POST("/v1/search", { body: { query: words } })),
  });
  const threads = useQuery<ListedThread[]>({
    enabled: wanted,
    gcTime: 0,
    queryKey: ["search", "threads", words],
    queryFn: async () => (await read(research.POST("/v1/threads/search", { body: { query: words } }))).threads,
  });
  const keys = (e: KeyboardEvent) => {
    if (e.key === "Escape") return onClose();
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const all = [input.current!, ...(box.current?.querySelectorAll<HTMLElement>("a") ?? [])];
    const at = all.indexOf(document.activeElement as HTMLElement);
    all[Math.min(Math.max(at + step, 0), all.length - 1)]?.focus();
  };
  const ready = found.isSuccess && threads.isSuccess;
  const none = ready && !found.data.matters.length && !found.data.files.length && !threads.data.length;
  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/30 p-3 pt-[10vh]"
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
    >
      <div
        ref={box}
        tabIndex={-1} // a click on plain text keeps the keyboard in here
        role="dialog"
        aria-modal="true"
        aria-label="Search"
        onKeyDown={keys}
        onClick={(e) => {
          if ((e.target as Element).closest("a")) onClose();
        }}
        className="flex max-h-[75vh] w-full max-w-[620px] flex-col rounded border border-line bg-page shadow-lg outline-none"
      >
        <label className="flex items-center gap-2.5 border-b border-line px-4 py-3">
          <SearchIcon size={16} aria-hidden className="shrink-0 text-soft" />
          <span className="sr-only">Search matters, threads and files</span>
          <input
            ref={input}
            value={text}
            maxLength={200}
            onChange={(e) => setText(e.target.value)}
            placeholder="Search matters, threads and files"
            className="min-w-0 flex-1 bg-transparent text-sm text-ink outline-none placeholder:text-soft"
          />
        </label>
        <div className="min-h-0 overflow-y-auto p-2">
          {!wanted && (
            <p className="m-0 px-3 py-2 text-[13px] text-soft">
              Type a name, a client, a matter number, or words from a question. To search inside the files of a matter,
              open its Files tab.
            </p>
          )}
          {wanted && !ready && !found.error && !threads.error && (
            <div className="px-3 py-2">
              <Waiting>Searching…</Waiting>
            </div>
          )}
          {(found.error ?? threads.error) && (
            <ErrorNote
              error={found.error ?? threads.error}
              retry={() => {
                void found.refetch();
                void threads.refetch();
              }}
            />
          )}
          <p role="status" className="m-0 px-3 text-[13px] text-soft">
            {none && "Nothing you can open has these words in its name."}
          </p>
          {!!found.data?.matters.length && (
            <Group key={`m ${words}`} name="Matters">
              {found.data.matters.map((m) => (
                <li key={m.id}>
                  <Link to="/matters/$matterId" params={{ matterId: m.id }} className={hit}>
                    {m.name}
                    <span className="block text-soft">
                      {[m.clientName, m.matterNumber].filter(Boolean).join(" · ")}
                    </span>
                  </Link>
                </li>
              ))}
            </Group>
          )}
          {!!threads.data?.length && (
            <Group key={`t ${words}`} name="Threads">
              {threads.data.map((t) => (
                <li key={t.id}>
                  <ThreadLink thread={t} className={hit}>
                    {t.title}
                    <MatterOf thread={t} />
                  </ThreadLink>
                </li>
              ))}
            </Group>
          )}
          {!!found.data?.files.length && (
            <Group key={`f ${words}`} name="Files">
              {found.data.files.map((f) => (
                <li key={f.id}>
                  <Link
                    to="/matters/$matterId/file"
                    params={{ matterId: f.matterId }}
                    search={{ file: f.id }}
                    className={hit}
                  >
                    {f.title || f.name}
                    <span className="block text-soft">
                      {[f.title && f.name, f.matterName].filter(Boolean).join(" · ")}
                    </span>
                  </Link>
                </li>
              ))}
            </Group>
          )}
        </div>
      </div>
    </div>
  );
}

const first = 5;

/** The first few of a kind, so that the next kind stays in sight. */
function Group({ name, children }: { name: string; children: ReactNode[] }) {
  const [all, setAll] = useState(false);
  return (
    <section aria-label={name}>
      <Eyebrow className="px-3 pt-3 pb-1">{name}</Eyebrow>
      <ul className="m-0 list-none p-0">{all ? children : children.slice(0, first)}</ul>
      {!all && children.length > first && (
        <button
          type="button"
          onClick={() => setAll(true)}
          className="cursor-pointer border-0 bg-transparent px-3 py-1.5 text-[13px] text-soft hover:text-ink"
        >
          Show more {name.toLowerCase()}
        </button>
      )}
    </section>
  );
}

/** Opens a thread in its matter, or on a page of its own when it has none. */
export const ThreadLink = ({
  thread,
  ...rest
}: {
  thread: Pick<ListedThread, "id" | "matterId">;
  className?: string;
  title?: string;
  activeProps?: { className: string };
  children: ReactNode;
}) =>
  thread.matterId ? (
    <Link
      to="/matters/$matterId/threads/$threadId"
      params={{ matterId: thread.matterId, threadId: thread.id }}
      {...rest}
    />
  ) : (
    <Link to="/threads/$threadId" params={{ threadId: thread.id }} {...rest} />
  );

export function MatterOf({ thread }: { thread: ListedThread }) {
  const matters = useMatters();
  const nameOf = (id: string) => matters.data?.find((m) => m.id === id)?.name ?? "";
  return (
    <span className="block truncate text-soft">
      {thread.matterId ? nameOf(thread.matterId) : "No matter. Only you can see it."}
      {thread.secondMatterId && ` with ${nameOf(thread.secondMatterId)}`}
    </span>
  );
}
