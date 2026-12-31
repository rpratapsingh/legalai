import {
  agents,
  ApiError,
  type ClearerQuestion,
  type Length,
  type LookIn,
  type Matter,
  type Question,
  read,
  research,
  type Task,
  type TaskKind,
} from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type KeyboardEvent, useEffect, useId, useRef, useState } from "react";
import { useMatterFiles, useSkills, useThreads } from "./data";
import { AttachFiles } from "./files";
import { remembered, Saving, useSaving } from "./savedfacts";
import { Chip, count, matching, mentioned, type Pick, running, type Runs, skillsNamed, SourcePicker } from "./sources";
import { AddMatter, BeforeAdding, MatterName } from "./twomatters";
import { Button, ErrorNote, Send } from "./ui";

/** A question and what was chosen for it. Whatever is left out stays as usual:
 *  every file, no other thread, a medium answer. */
export type Asked = {
  text: string;
  confirmed?: boolean;
  lookIn?: LookIn;
  work?: boolean;
  /** The agent shows its plan and waits for a yes. */
  planFirst?: boolean;
  /** What the agent writes: an answer, or what the other side could argue. */
  kind?: TaskKind;
  fileIds?: string[];
  readThreads?: string[];
  length?: Length;
  /** Search again, also when the case facts could answer it. */
  lookDeeper?: boolean;
  /** A saved instruction to run. */
  skillId?: string;
  /** Another matter for the thread to read from now on. */
  secondMatterId?: string;
};

/** The choices of an earlier question, to ask it, or the next one, the same way. A thread that
 *  reads another second matter by now can't be named here again. */
export const sameAs = (q: Question | Task, second?: string): Omit<Asked, "text"> => ({
  lookIn: "lookIn" in q ? q.lookIn : undefined,
  fileIds: q.fileIds,
  readThreads: q.readThreads.flatMap((t) =>
    typeof t === "string" ? t : t.secondMatterId && t.secondMatterId !== second ? [] : t.id,
  ),
  length: q.length,
  kind: "kind" in q ? q.kind : undefined,
  planFirst: "planFirst" in q ? q.planFirst : undefined,
  skillId: q.skill?.id,
});

const places: Record<LookIn, string> = { both: "Case files and law", files: "Case files only", law: "Law only" };
const ways = {
  quick: "Quick answer",
  plan: "Plan it first",
  work: "Work through it",
  counterview: "Counterview",
  document: "Write a document",
};
type Way = keyof typeof ways;
const lengths: Record<Length, string> = { short: "Short", medium: "Medium", long: "Long" };

/** A skill belongs to one person until the firm approves it, so a colleague can't run it again. */
class SkillGone extends Error {}

/** Asks in a thread, or starts one. "work" hands it to the agent, which chooses
 *  its own steps; otherwise it is a quick answer. A retry after a failure
 *  reuses the same id, so nothing can be asked twice. Without a matter it asks about the
 *  law alone, and nothing else is sent. */
/** Sends a question. done hears where it went, because the page may show another
 *  matter by the time the answer comes. */
export function useAsk(
  matterId: string | undefined,
  threadId: string | undefined,
  done: (threadId: string, matterId: string | undefined) => void,
) {
  const queries = useQueryClient();
  const attempt = useRef<{ key: string; id: string }>(undefined);
  return useMutation({
    mutationFn: async (asked: Asked): Promise<{ threadId: string; matterId?: string }> => {
      const { text, confirmed = false, lookIn = "both", work = false } = asked;
      const { fileIds = [], readThreads = [], length = "medium", lookDeeper = false } = asked;
      const { planFirst = false, kind = "answer", skillId, secondMatterId } = asked;
      const key = JSON.stringify([
        matterId,
        threadId,
        text,
        confirmed,
        lookIn,
        work,
        fileIds,
        readThreads,
        length,
        lookDeeper,
        planFirst,
        kind,
        skillId,
        secondMatterId,
      ]);
      if (attempt.current?.key !== key) attempt.current = { key, id: crypto.randomUUID() };
      const body = { id: attempt.current.id, threadId, text, confirmed, fileIds, readThreads, length, skillId };
      const sent = !matterId
        ? read(
            research.POST("/v1/questions", {
              body: { id: attempt.current.id, threadId, text, confirmed, length, skillId },
            }),
          )
        : work
          ? read(
              agents.POST("/v1/matters/{matterId}/tasks", {
                params: { path: { matterId } },
                body: { ...body, planFirst, kind },
              }),
            )
          : read(
              research.POST("/v1/matters/{matterId}/questions", {
                params: { path: { matterId } },
                body: { ...body, lookIn, lookDeeper, secondMatterId },
              }),
            );
      const { threadId: started } = await sent.catch((e: unknown) => {
        throw skillId && e instanceof ApiError && e.status === 404 ? new SkillGone() : e;
      });
      return { threadId: started, matterId };
    },
    onSuccess: async (r) => {
      attempt.current = undefined;
      await Promise.all([
        queries.invalidateQueries({ queryKey: ["thread", r.threadId] }),
        queries.invalidateQueries({ queryKey: ["tasks", r.threadId] }),
        queries.invalidateQueries({ queryKey: ["threads", r.matterId] }),
        queries.invalidateQueries({ queryKey: ["my-threads"] }),
      ]);
      done(r.threadId, r.matterId);
    },
  });
}

const select = "rounded border border-line bg-page px-1.5 py-1.5 text-ink";
const mostThreads = 3;

/** The reply box. With a matter it also takes files, which go to Files, and lets the
 *  lawyer choose what to read. "plain" is for words to an agent already at work. */
export function AskBox({
  label,
  onAsk,
  busy,
  error,
  matter,
  threadId,
  plain,
  law,
  start = "",
  add,
  second,
  mayAdd,
  startWith,
}: {
  start?: string;
  /** Words to put in the box, after what is there. A new number puts them in again. */
  add?: { n: number; text: string };
  label: string;
  onAsk: (asked: Asked) => Promise<unknown>;
  busy: boolean;
  error: unknown;
  matter?: Matter;
  /** The open thread, which is read anyway and so is not offered after an @. */
  threadId?: string;
  plain?: boolean;
  /** The other matter this thread reads. */
  second?: string;
  /** A second matter may be added, if the firm allows it. */
  mayAdd?: boolean;
  /** One to begin with, until it is taken out. */
  startWith?: string;
  /** For a question of law without a matter: it reads no file and no other thread. */
  law?: boolean;
}) {
  const [text, setText] = useState(start);
  const [lookIn, setLookIn] = useState<LookIn>("both");
  const [way, setWay] = useState<Way>("quick");
  const [adding, setAdding] = useState(startWith);
  const [noFact, setNoFact] = useState(false); // said that a fact can't be saved from here
  const both = second ?? adding;
  // The agent works for one matter only: its rows are open to everyone on it.
  const work = way !== "quick" && !both;
  const [length, setLength] = useState<Length>("medium");
  const [files, setFiles] = useState<string[]>([]);
  const [threads, setThreads] = useState<Pick[]>([]);
  const [open, setOpen] = useState(false); // the list of sources
  const [all, setAll] = useState(false); // on a phone: every choice, not only the way to answer
  const [words, setWords] = useState<string>(); // what stands behind an @
  const [slash, setSlash] = useState<string>(); // what stands behind a / at the start
  const [skill, setSkill] = useState<Runs>();
  const [usual, setUsual] = useState<Way>(); // what a skill with a format changed
  const [at, setAt] = useState(0); // the marked line of that list
  const area = useRef<HTMLTextAreaElement>(null);
  const caret = useRef<number>(undefined);
  const put = useRef(0);
  const listId = useId();

  const chooses = !!matter && !plain;
  const runsSkills = chooses || !!law;
  const saving = useSaving(matter?.id ?? "");
  const lawOnly = lookIn === "law" && !work;
  const naming = chooses && words !== undefined;
  const allFiles = useMatterFiles(matter?.id ?? "", naming || (chooses && files.length > 0));
  const allThreads = useThreads(matter?.id ?? "", naming);
  const skills = useSkills(runsSkills && slash !== undefined);
  const runs = runsSkills && slash !== undefined ? skillsNamed(slash, skills.data) : [];
  const named = naming
    ? matching(
        words,
        allFiles.data ?? [],
        // What was said about another matter stays with the people who can open that one too.
        (allThreads.data ?? []).filter((t) => t.id !== threadId && (!t.secondMatterId || t.secondMatterId === both)),
      )
    : [];
  const found = runs.length > 0 ? runs : named;
  const marked = Math.min(at, found.length - 1);

  const clearer = useMutation<ClearerQuestion, Error, string>({
    mutationFn: (asked) =>
      read(
        research.POST("/v1/matters/{matterId}/clearer-question", {
          params: { path: { matterId: matter!.id } },
          body: { text: asked, secondMatterId: both },
        }),
      ),
  });
  const write = (next: string) => {
    setText(next.slice(0, 2000));
    clearer.reset(); // a proposal is for the words it was made from
    setNoFact(false);
  };
  useEffect(() => {
    if (!add || put.current === add.n) return;
    put.current = add.n;
    setText((t) => (t.trim() ? `${t.trimEnd()}\n${add.text}` : add.text).slice(0, 2000));
    clearer.reset();
    area.current?.focus();
  }, [add]);
  // After a name was put in, the caret goes behind it.
  useEffect(() => {
    if (caret.current === undefined) return;
    area.current?.setSelectionRange(caret.current, caret.current);
    caret.current = undefined;
  }, [text]);

  const look = () => {
    const el = area.current;
    const before = el && el.selectionStart === el.selectionEnd ? el.value.slice(0, el.selectionStart) : "";
    setSlash(running(before));
    setWords(mentioned(before));
  };
  const run = (s: Runs) => {
    const rest = text.slice(area.current?.selectionStart ?? text.length).trimStart();
    caret.current = 0;
    write(rest);
    setSlash(undefined);
    setAt(0);
    setSkill(s);
    if (chooses && !both && s.hasFormat && way !== "document") {
      setUsual((u) => u ?? way);
      setWay("document"); // a format is for something written, not for an answer
    }
  };
  const dropSkill = () => {
    setSkill(undefined);
    if (usual) setWay(usual); // the next question is asked the way the lawyer had chosen
    setUsual(undefined);
  };
  const choose = (p: Pick | (typeof runs)[number]) => {
    if (p.kind === "skill") return run(p);
    const end = area.current?.selectionStart ?? text.length;
    const from = text.lastIndexOf("@", end - 1);
    const name = `“${p.name}” `;
    caret.current = from + name.length;
    write(text.slice(0, from) + name + text.slice(end).trimStart());
    setWords(undefined);
    setAt(0);
    if (p.kind === "thread") {
      setThreads((all) => (all.some((t) => t.id === p.id) ? all : [...all, p].slice(-mostThreads)));
      return;
    }
    setFiles((all) => (all.includes(p.id) ? all : [...all, p.id]));
    if (lookIn === "law") setLookIn("both"); // a named file must be read
  };
  const send = async (e?: FormEvent) => {
    e?.preventDefault();
    const says = text.trim() || skill?.name; // a skill can run without another word
    if (!says || busy || saving.busy) return;
    if (slash !== undefined && skills.isPending) return; // it may name a skill that is still loading
    const fact = chooses && !skill ? remembered(text) : undefined;
    if (fact && both) return setNoFact(true);
    if (fact) {
      try {
        await saving.save([{ id: crypto.randomUUID(), text: fact }]);
        write("");
      } catch {
        // shown above the box; the words are kept
      }
      return;
    }
    const asked: Asked = { text: says };
    if (law) {
      Object.assign(asked, { length, skillId: skill?.id });
    } else if (!plain) {
      Object.assign(asked, { work, length });
      if (!work) asked.lookIn = lookIn;
      if (way === "plan") asked.planFirst = true;
      if (way === "counterview" || way === "document") asked.kind = way;
      if (!lawOnly) asked.fileIds = files;
      asked.readThreads = threads.map((t) => t.id);
      if (skill) asked.skillId = skill.id;
      if (adding && !second) asked.secondMatterId = adding;
    }
    try {
      await onAsk(asked);
    } catch {
      return; // shown below; the text and the choices are kept
    }
    write("");
    setWords(undefined);
    setSlash(undefined);
    dropSkill();
    // The next question starts from every file again, so nothing stays left out unseen.
    setFiles([]);
    setThreads([]);
    setOpen(false);
    setAdding(undefined); // the thread keeps it from now on
  };
  const keys = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    if (found.length > 0) {
      const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
      if (step) {
        e.preventDefault();
        setAt((marked + step + found.length) % found.length);
        return;
      }
      if (e.key === "Enter" || e.key === "Tab") {
        e.preventDefault();
        choose(found[marked]!);
        return;
      }
    }
    if (e.key === "Escape" && (slash !== undefined || words !== undefined)) {
      e.stopPropagation();
      setWords(undefined);
      setSlash(undefined);
      return;
    }
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      void send();
    }
  };
  const nameOf = (id: string) => allFiles.data?.find((f) => f.id === id)?.name ?? "File";
  return (
    <form onSubmit={send}>
      {error instanceof SkillGone ? (
        <p role="alert" className="my-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
          This couldn't run. Its skill belongs to someone else or was deleted, or you no longer have access to what it
          reads. Ask in your own words, or type / to run another skill.
        </p>
      ) : error ? (
        <ErrorNote error={error} />
      ) : null}
      {chooses && open && !lawOnly && (
        <SourcePicker matterId={matter.id} chosen={files} onChange={setFiles} onClose={() => setOpen(false)} />
      )}
      {clearer.error && <ErrorNote error={clearer.error} />}
      {clearer.data && <Proposal of={clearer.data} onUse={write} onIgnore={() => clearer.reset()} />}
      <Saving of={saving} />
      {noFact && (
        <p role="alert" className="my-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
          A fact can't be saved from a thread that reads two matters. Save it under Case facts of the matter it belongs
          to.
        </p>
      )}
      <div className="relative rounded border border-line bg-page p-3 focus-within:border-soft">
        {found.length > 0 && (
          <div
            id={listId}
            role="listbox"
            aria-label={runs.length > 0 ? "Skills" : "Files and threads"}
            className="absolute bottom-full left-0 z-10 mb-1 max-h-64 w-full overflow-y-auto rounded border border-line bg-page p-1 text-[13px] shadow-sm"
          >
            {found.map((p, i) => (
              <div
                key={p.id}
                id={`${listId}-${i}`}
                role="option"
                tabIndex={-1}
                aria-selected={i === marked}
                onMouseDown={(e) => {
                  e.preventDefault(); // the box keeps the caret
                  choose(p);
                }}
                onMouseEnter={() => setAt(i)}
                className={`flex cursor-pointer items-center justify-between gap-3 rounded px-2 py-1.5 ${i === marked ? "bg-side" : ""}`}
              >
                <span className="truncate">{p.name}</span>
                <span className="shrink-0 text-soft">{lineOf(p)}</span>
              </div>
            ))}
          </div>
        )}
        <textarea
          ref={area}
          aria-label={label}
          aria-autocomplete={runsSkills ? "list" : undefined}
          aria-controls={found.length > 0 ? listId : undefined}
          aria-activedescendant={found.length > 0 ? `${listId}-${marked}` : undefined}
          placeholder={
            chooses
              ? `${label}… Type @ to name a file or a thread, / to run a skill${both ? "" : ", or “Remember …” to save a fact"}.`
              : law
                ? `${label}… Type / to run a skill.`
                : `${label}…`
          }
          rows={2}
          maxLength={2000}
          value={text}
          onChange={(e) => {
            write(e.target.value);
            setAt(0);
            look();
          }}
          onClick={look}
          onBlur={() => {
            setWords(undefined);
            setSlash(undefined);
          }}
          onKeyDown={keys}
          className="block w-full resize-none bg-transparent outline-none placeholder:text-soft"
        />
        {runsSkills && slash !== undefined && skills.isSuccess && runs.length === 0 && (
          <p role="status" className="m-0 mt-1 text-xs text-soft">
            No skill has this name. You can write one in My skills.
          </p>
        )}
        {skills.error && slash !== undefined && <ErrorNote error={skills.error} />}
        {runsSkills && (skill || files.length > 0 || threads.length > 0 || (chooses && both)) && (
          <div aria-label="Chosen for this question" role="group" className="mt-2 flex flex-wrap items-center gap-1.5">
            {skill && <span className="text-xs text-soft">With the skill</span>}
            {skill && (
              <Chip remove={`Leave out ${skill.name}`} onRemove={dropSkill}>
                {skill.name}
              </Chip>
            )}
            {files.length > 0 && !lawOnly && <span className="text-xs text-soft">Read only</span>}
            {!lawOnly &&
              files.slice(0, 5).map((id) => (
                <Chip
                  key={id}
                  remove={`Leave out ${nameOf(id)}`}
                  onRemove={() => setFiles((all) => all.filter((x) => x !== id))}
                >
                  {nameOf(id)}
                </Chip>
              ))}
            {!lawOnly && files.length > 5 && <span className="text-xs text-soft">and {files.length - 5} more</span>}
            {chooses && both && (
              <span className="text-xs text-soft">
                {files.length > 0 && !lawOnly ? "of this matter, and every file of" : "Also reads"}
              </span>
            )}
            {chooses &&
              both &&
              (second ? (
                <span className="rounded bg-side px-2 py-1 text-xs">
                  <MatterName id={both} />
                </span>
              ) : (
                <Chip
                  remove="Leave out the other matter"
                  onRemove={() => {
                    setAdding(undefined);
                    // A thread that read that matter goes with it.
                    setThreads((all) => all.filter((t) => !t.secondMatterId));
                  }}
                >
                  <MatterName id={both} />
                </Chip>
              ))}
            {threads.length > 0 && <span className="text-xs text-soft">With the thread</span>}
            {threads.map((t) => (
              <Chip
                key={t.id}
                remove={`Leave out ${t.name}`}
                onRemove={() => setThreads((all) => all.filter((x) => x.id !== t.id))}
              >
                {t.name}
              </Chip>
            ))}
          </div>
        )}
        {chooses && adding && !second && <BeforeAdding matter={matter} second={adding} threadId={threadId} />}
        <div className="mt-2 flex items-end justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            {matter && <AttachFiles matterId={matter.id} />}
            {!plain && !law && (
              <span className="md:hidden">
                <Button quiet aria-expanded={all} onClick={() => setAll((a) => !a)}>
                  {all
                    ? "Fewer choices"
                    : `Choices: ${ways[both ? "quick" : way]}${!work && lookIn !== "both" ? `, ${places[lookIn]}` : ""}`}
                </Button>
              </span>
            )}
            <div className={`flex flex-wrap items-center gap-2 ${all || law ? "" : "max-md:hidden"}`}>
              {!plain && !law && !both && (
                <label className="text-[13px] text-soft">
                  <span className="sr-only">How to answer</span>
                  <select
                    value={way}
                    onChange={(e) => {
                      setWay(e.target.value as Way);
                      setUsual(undefined);
                    }}
                    className={select}
                  >
                    {(Object.keys(ways) as Way[]).map((w) => (
                      <option key={w} value={w}>
                        {ways[w]}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {!plain && !law && !work && (
                <label className="text-[13px] text-soft">
                  <span className="sr-only">Look in</span>
                  <select value={lookIn} onChange={(e) => setLookIn(e.target.value as LookIn)} className={select}>
                    {(Object.keys(places) as LookIn[])
                      .filter((p) => !both || p !== "law")
                      .map((p) => (
                        <option key={p} value={p}>
                          {places[p]}
                        </option>
                      ))}
                  </select>
                </label>
              )}
              {chooses && !lawOnly && (
                <Button quiet aria-expanded={open} onClick={() => setOpen((o) => !o)}>
                  {files.length > 0 ? `Sources: ${count(files.length, "file")}` : "Sources: every file"}
                </Button>
              )}
              {chooses && mayAdd && !both && (
                <AddMatter
                  matterId={matter.id}
                  onPick={(id) => {
                    setAdding(id);
                    if (lookIn === "law") setLookIn("both");
                  }}
                />
              )}
              {!plain && (
                <label className="text-[13px] text-soft">
                  Length{" "}
                  <select value={length} onChange={(e) => setLength(e.target.value as Length)} className={select}>
                    {(Object.keys(lengths) as Length[]).map((l) => (
                      <option key={l} value={l}>
                        {lengths[l]}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {chooses && (
                <Button quiet disabled={!text.trim() || clearer.isPending} onClick={() => clearer.mutate(text.trim())}>
                  {clearer.isPending ? "Rewording…" : "Make my question clearer"}
                </Button>
              )}
            </div>
          </div>
          <Send disabled={busy || saving.busy || (!text.trim() && !skill)} />
        </div>
      </div>
    </form>
  );
}

const lineOf = (p: Pick | { kind: "skill"; own: boolean }) =>
  p.kind === "skill" ? (p.own ? "My skill" : "Firm skill") : p.kind === "file" ? "File" : "Thread";

/** A clearer wording. Nothing changes until the lawyer takes it. */
function Proposal({
  of,
  onUse,
  onIgnore,
}: {
  of: ClearerQuestion;
  onUse: (text: string) => void;
  onIgnore: () => void;
}) {
  return (
    <div role="status" className="mb-2 rounded border border-line bg-side p-3 text-[13px]">
      {of.outcome === "clearer" ? (
        <>
          <p className="m-0 mb-1 text-soft">A clearer way to ask it:</p>
          <p className="m-0 text-sm whitespace-pre-wrap">{of.text}</p>
        </>
      ) : of.outcome === "refused" ? (
        <p className="m-0">
          This isn't something legalAI does. It helps with legal research, case files, drafting and contracts.
        </p>
      ) : (
        <p className="m-0">We found no clearer wording that says exactly what yours says. Ask it as it is.</p>
      )}
      <div className="mt-2 flex gap-2">
        {of.outcome === "clearer" && <Button onClick={() => onUse(of.text)}>Use this</Button>}
        <Button quiet onClick={onIgnore}>
          {of.outcome === "clearer" ? "Keep mine" : "Close"}
        </Button>
      </div>
    </div>
  );
}
