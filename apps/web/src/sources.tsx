import type { Length, MatterFile, Question, SkillList, Task } from "@legalai/api-client";
import { type ReactNode, useMemo, useState } from "react";
import { useMatterFiles, useThreads } from "./data";
import { useFolders } from "./folders";
import { KINDS } from "./reading";
import { MatterName } from "./twomatters";
import { Button, ErrorNote, Waiting, X } from "./ui";

export const count = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

type Group = { key: string; name: string; ids: string[] };

/** The lawyer's own folders, then legalAI's, each with the files it holds. */
function groups(files: MatterFile[], folders: { id: string; name: string }[]): Group[] {
  const of = (key: string, name: string, which: (f: MatterFile) => boolean) => ({
    key,
    name,
    ids: files.filter(which).map((f) => f.id),
  });
  return [
    ...folders.map((d) => of(d.id, d.name, (f) => f.folderId === d.id)),
    ...KINDS.map((k) => of(k.type, `${k.name} (sorted by legalAI)`, (f) => f.docType === k.type)),
  ].filter((g) => g.ids.length > 0);
}

/** Ticks the files a question may read. Ticking a folder ticks the files now in it. */
export function SourcePicker({
  matterId,
  chosen,
  onChange,
  onClose,
}: {
  matterId: string;
  chosen: string[];
  onChange: (ids: string[]) => void;
  onClose: () => void;
}) {
  const files = useMatterFiles(matterId);
  const folders = useFolders(matterId);
  const [words, setWords] = useState("");
  const ready = useMemo(() => (files.data ?? []).filter((f) => f.status === "ready"), [files.data]);
  const has = (s: string) => s.toLowerCase().includes(words.trim().toLowerCase());
  const shownGroups = groups(ready, folders.data ?? []).filter((g) => has(g.name));
  const shown = ready.filter((f) => has(f.name) || has(f.title));
  const tick = (ids: string[], on: boolean) =>
    onChange(on ? [...new Set([...chosen, ...ids])] : chosen.filter((id) => !ids.includes(id)));
  const waiting = (files.data?.length ?? 0) - ready.length;
  return (
    <fieldset className="mb-2 rounded border border-line bg-page p-3 text-[13px]">
      <legend className="sr-only">Sources</legend>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <input
          type="search"
          aria-label="Search files and folders"
          placeholder="Search files and folders"
          value={words}
          onChange={(e) => setWords(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
          className="min-w-0 flex-1 rounded border border-line bg-page px-3 py-1.5 text-ink"
        />
        <Button quiet disabled={chosen.length === 0} onClick={() => onChange([])}>
          Use every file
        </Button>
        <Button quiet onClick={onClose}>
          Done
        </Button>
      </div>
      {files.isPending && <Waiting>Loading files…</Waiting>}
      {files.error && <ErrorNote error={files.error} retry={() => void files.refetch()} />}
      {files.data && ready.length === 0 && <p className="m-0 text-soft">No file in this matter has been read yet.</p>}
      <ul className="m-0 max-h-56 list-none overflow-y-auto p-0">
        {shownGroups.map((g) => {
          const on = g.ids.filter((id) => chosen.includes(id)).length;
          return (
            <li key={g.key}>
              <label className="flex cursor-pointer items-center gap-2 rounded px-1 py-1 font-medium hover:bg-side">
                <input
                  type="checkbox"
                  checked={on === g.ids.length}
                  ref={(el) => {
                    if (el) el.indeterminate = on > 0 && on < g.ids.length;
                  }}
                  onChange={(e) => tick(g.ids, e.target.checked)}
                />
                <span className="min-w-0 truncate">{g.name}</span>
                <span className="ml-auto shrink-0 font-normal text-soft">{count(g.ids.length, "file")}</span>
              </label>
            </li>
          );
        })}
        {shown.map((f) => (
          <li key={f.id}>
            <label className="flex cursor-pointer items-center gap-2 rounded px-1 py-1 hover:bg-side">
              <input type="checkbox" checked={chosen.includes(f.id)} onChange={(e) => tick([f.id], e.target.checked)} />
              <span className="min-w-0 truncate">{f.name}</span>
            </label>
          </li>
        ))}
      </ul>
      {ready.length > 0 && shown.length + shownGroups.length === 0 && (
        <p className="m-0 text-soft">No file or folder has this name.</p>
      )}
      {waiting > 0 && (
        <p className="m-0 mt-2 text-soft">
          {count(waiting, "file")} can't be chosen, because {waiting === 1 ? "it hasn't" : "they haven't"} been read.
        </p>
      )}
    </fieldset>
  );
}

export type Pick = { kind: "file" | "thread"; id: string; name: string; secondMatterId?: string };

/** What the caret stands behind: the words after an @ that begins a word. */
export const mentioned = (before: string) => /(?:^|\s)@([^@\n]{0,60})$/.exec(before)?.[1];

/** Files and threads with these words in their name, files first. */
export function matching(
  words: string,
  files: MatterFile[],
  threads: { id: string; title: string; secondMatterId?: string }[],
): Pick[] {
  const want = words.trim().toLowerCase();
  return [
    ...files
      .filter(
        (f) => f.status === "ready" && (f.name.toLowerCase().includes(want) || f.title.toLowerCase().includes(want)),
      )
      .slice(0, 6)
      .map((f) => ({ kind: "file" as const, id: f.id, name: f.name })),
    ...threads
      .filter((t) => t.title.toLowerCase().includes(want))
      .slice(0, 4)
      .map((t) => ({ kind: "thread" as const, id: t.id, name: t.title, secondMatterId: t.secondMatterId })),
  ];
}

/** What the box begins with, behind a / : the name of a skill, or part of it. */
export const running = (before: string) => /^\/([^\n]{0,80})$/.exec(before)?.[1];

export type Runs = { id: string; name: string; hasFormat: boolean };

/** Skills with these words in their name, one's own first. */
export function skillsNamed(words: string, all: SkillList | undefined): (Runs & { kind: "skill"; own: boolean })[] {
  const want = words.trim().toLowerCase();
  return [
    ...(all?.skills ?? []).map((s) => ({ ...s, hasFormat: !!s.format, own: true })),
    ...(all?.firm ?? []).map((s) => ({ ...s, own: false })),
  ]
    .filter((s) => s.name.toLowerCase().includes(want))
    .slice(0, 8)
    .map(({ id, name, hasFormat, own }) => ({ kind: "skill", id, name, hasFormat, own }));
}

export function Chip({ children, onRemove, remove }: { children: ReactNode; onRemove: () => void; remove: string }) {
  return (
    <span className="inline-flex max-w-full items-center gap-1 rounded bg-side px-2 py-1 text-xs">
      <span className="truncate">{children}</span>
      <button type="button" aria-label={remove} onClick={onRemove} className="cursor-pointer text-soft hover:text-ink">
        <X size={12} aria-hidden />
      </button>
    </span>
  );
}

const lengths: Record<Length, string> = { short: "Short answer", medium: "", long: "Long answer" };

/** What the lawyer chose for a question, under its words. Nothing when all was left as it is. */
export function Chosen({ matterId, of, plain }: { matterId: string; of: Question | Task; plain?: boolean }) {
  const files = useMatterFiles(matterId, of.fileIds.length > 0);
  const threads = useThreads(matterId, of.readThreads.length > 0);
  const names = of.fileIds.map((id) => files.data?.find((f) => f.id === id)?.name ?? "a file that is no longer here");
  const said = of.readThreads.map((t) =>
    typeof t === "string" ? (threads.data?.find((x) => x.id === t)?.title ?? "a thread") : t.title,
  );
  const lines = [
    of.skill && `With the skill “${of.skill.name}”`,
    names.length > 0 &&
      (files.isPending
        ? `Read only ${count(names.length, "file")}`
        : `Read only: ${names.slice(0, 3).join(", ")}${names.length > 3 ? ` and ${names.length - 3} more` : ""}`),
    said.length > 0 &&
      `With ${said.length === 1 ? "the thread" : "the threads"} ${said.map((s) => `“${s}”`).join(", ")}`,
    lengths[of.length],
  ].filter(Boolean);
  const second = "secondMatterId" in of ? of.secondMatterId : undefined;
  if (lines.length === 0 && !second) return null;
  const look = plain ? "m-0 mb-1 text-soft" : "-mt-3 mb-4 ml-auto w-fit max-w-[85%] text-right text-xs text-soft";
  return (
    <p className={look}>
      {lines.join(" · ")}
      {second && (
        <>
          {lines.length > 0 && " · "}
          Also read “<MatterName id={second} />”
        </>
      )}
    </p>
  );
}
