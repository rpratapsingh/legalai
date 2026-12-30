import { type Skill, core, read, type SkillWords, type WordFormat } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { useSkills } from "./data";
import { status, WordFile, Wording } from "./library";
import { Page } from "./shell";
import { count } from "./sources";
import { Button, ErrorNote, Field, Label, Waiting } from "./ui";

/** Instructions a person saves once and runs by typing / in the ask box. */
export function Skills() {
  const list = useSkills();
  const [editing, setEditing] = useState<Skill | "new">();
  const all = list.data?.skills ?? [];
  const firm = list.data?.firm ?? [];
  if (editing)
    return (
      <Page>
        <h1 className="m-0 mb-5 text-xl font-semibold">
          {editing === "new" ? "New skill" : `Change “${editing.name}”`}
        </h1>
        <Editor of={editing === "new" ? undefined : editing} onClose={() => setEditing(undefined)} />
      </Page>
    );
  const full = !!list.data && all.length >= list.data.most;
  return (
    <Page>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="max-w-xl">
          <h1 className="m-0 text-xl font-semibold">My skills</h1>
          <p className="m-0 mt-1 mb-5 text-sm text-soft">
            Instructions you use again and again. Type <kbd>/</kbd> in the ask box to run one. Nobody else can read
            yours, but a thread shows its matter's team the name of the skill it ran.
          </p>
        </div>
        {list.isSuccess && !full && <Button onClick={() => setEditing("new")}>New skill</Button>}
      </div>
      {list.isPending && <Waiting>Loading your skills…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {full && <p className="text-[13px] text-warn">You can keep {list.data.most}. Delete one to add another.</p>}
      {list.isSuccess && all.length === 0 && <p className="text-soft">You have none yet.</p>}
      <ul className="m-0 list-none p-0">
        {all.map((s) => (
          <One key={s.id} skill={s} onEdit={() => setEditing(s)} />
        ))}
      </ul>
      {firm.length > 0 && (
        <section className="mt-8">
          <h2 className="m-0 text-[15px] font-semibold">From your firm</h2>
          <p className="m-0 mt-1 mb-3 text-[13px] text-soft">Approved for everyone. You can run these with / too.</p>
          <ul className="m-0 list-none p-0">
            {firm.map((s) => (
              <li key={s.id} className="border-t border-line py-2.5">
                <Link to="/library/$itemId" params={{ itemId: s.id }} className="font-medium text-ink">
                  {s.name}
                </Link>
                {s.about && <p className="m-0 text-[13px] text-soft">{s.about}</p>}
              </li>
            ))}
          </ul>
        </section>
      )}
    </Page>
  );
}

const shared = {
  suggested: { look: "open", says: "Waiting for approval" },
  approved: { look: "ok", says: "Shared with the firm" },
  refused: { look: "warn", says: "Not approved" },
  withdrawn: { look: undefined, says: "Withdrawn" },
} as const;

function One({ skill, onEdit }: { skill: Skill; onEdit: () => void }) {
  const cache = useQueryClient();
  const [asking, setAsking] = useState<"share" | "delete">();
  const version = useRef(crypto.randomUUID()); // the same one, however often it is sent
  const settle = async () => {
    setAsking(undefined);
    version.current = crypto.randomUUID();
    await Promise.all([
      cache.invalidateQueries({ queryKey: ["skills"] }),
      cache.invalidateQueries({ queryKey: ["library"] }),
    ]);
  };
  const path = { skillId: skill.id };
  const share = useMutation({
    mutationFn: () =>
      read(core.POST("/v1/skills/{skillId}/share", { params: { path }, body: { versionId: version.current } })),
    onSuccess: settle,
  });
  const remove = useMutation({
    mutationFn: () => read(core.DELETE("/v1/skills/{skillId}", { params: { path } })),
    onSuccess: settle,
  });
  const at = skill.shared;
  const offer = !at || at.changed || at.state === "refused" || at.state === "withdrawn";
  return (
    <li className="border-t border-line py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <p className="m-0 flex flex-wrap items-center gap-2 font-medium">
            {skill.name}
            {skill.format && <Label>With a format</Label>}
            {at && (
              <Link to="/library/$itemId" params={{ itemId: skill.id }} className="no-underline">
                {at.state === "approved" && !at.live ? (
                  <Label look="warn">Retired by the firm</Label>
                ) : (
                  <Label look={shared[at.state].look}>{shared[at.state].says}</Label>
                )}
              </Link>
            )}
            {at && at.state !== "approved" && at.live && <Label>An earlier version is shared</Label>}
            {at?.changed && <Label look="warn">Changed since</Label>}
          </p>
          <p className="m-0 mt-0.5 line-clamp-2 text-[13px] wrap-anywhere text-soft">{skill.text}</p>
        </div>
        <span className="flex shrink-0 gap-2">
          <Button quiet aria-label={`Change ${skill.name}`} onClick={onEdit}>
            Change
          </Button>
          {offer && (
            <Button quiet aria-label={`Share ${skill.name} with the firm`} onClick={() => setAsking("share")}>
              {at ? "Share again" : "Share with the firm"}
            </Button>
          )}
          <Button quiet aria-label={`Delete ${skill.name}`} onClick={() => setAsking("delete")}>
            Delete
          </Button>
        </span>
      </div>
      {asking && (
        <div role="group" aria-label={skill.name} className="mt-3 rounded bg-side px-4 py-3 text-[13px]">
          <p className="m-0">
            {asking === "delete"
              ? at
                ? "Delete it for you? The copy in the firm library stays."
                : "Delete this skill? It can't be brought back."
              : "Your firm's library approvers will read it. After a yes from one of them, everyone in the firm can read and run it."}
          </p>
          {asking === "share" && skill.fromMatter && (
            <p className="m-0 mt-1 font-medium">
              Its format comes from a file of a matter. Check once more that it names nobody and gives nothing away.
            </p>
          )}
          <div className="mt-2 flex gap-2">
            {asking === "delete" ? (
              <Button disabled={remove.isPending} onClick={() => remove.mutate()}>
                Yes, delete it
              </Button>
            ) : (
              <Button disabled={share.isPending} onClick={() => share.mutate()}>
                Send it for approval
              </Button>
            )}
            <Button quiet onClick={() => setAsking(undefined)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {(share.error ?? remove.error) && <ErrorNote error={share.error ?? remove.error} />}
    </li>
  );
}

const area = "mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink";

function Editor({ of, onClose }: { of?: Skill; onClose: () => void }) {
  const cache = useQueryClient();
  const id = useRef(of?.id ?? crypto.randomUUID());
  const [words, setWords] = useState<SkillWords>({
    name: of?.name ?? "",
    text: of?.text ?? "",
    format: of?.format ?? "",
    fromMatter: of?.fromMatter ?? false,
  });
  const [taken, setTaken] = useState<WordFormat>();
  const [checked, setChecked] = useState(false);
  const set = (more: Partial<SkillWords>) => setWords((w) => ({ ...w, ...more }));
  const save = useMutation({
    mutationFn: () =>
      read(core.PUT("/v1/skills/{skillId}", { params: { path: { skillId: id.current } }, body: words })),
    onSuccess: async () => {
      await cache.invalidateQueries({ queryKey: ["skills"] });
      onClose();
    },
  });
  const unread = !!taken && !!words.format.trim() && !checked;
  return (
    <form
      className="flex max-w-3xl flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <Field
        label="Name"
        required
        maxLength={80}
        placeholder="For example: Reply to a legal notice"
        value={words.name}
        onChange={(e) => set({ name: e.target.value })}
      />
      <label className="block text-[13px] text-soft">
        What to do
        <textarea
          required
          rows={5}
          maxLength={2000}
          value={words.text}
          placeholder="For example: Answer each point of the notice in turn. Say which paper supports each answer."
          onChange={(e) => set({ text: e.target.value })}
          className={area}
        />
      </label>
      <WordFile<WordFormat>
        title="Take the format from a Word file"
        about="Choose a file that is in one of your matters. Our own code takes out names, dates, amounts and numbers before you see it. No AI model reads the file for this."
        warning={words.format.trim() ? "This replaces the format below." : undefined}
        tooLong="This file is too long for a format. Choose a shorter one."
        bring={async (matterId, fileId) =>
          core.GET("/v1/matters/{matterId}/files/{fileId}/format", { params: { path: { matterId, fileId } } })
        }
        onTaken={(got) => {
          setTaken(got);
          setChecked(false);
          set({ format: got.text, fromMatter: true });
        }}
        says={() => "The format is below. Read it before you save."}
      />
      <label className="block text-[13px] text-soft">
        Format to follow, optional
        <textarea
          rows={words.format ? 14 : 3}
          maxLength={12000}
          value={words.format}
          onChange={(e) => {
            set({ format: e.target.value });
            setChecked(false);
          }}
          className={area}
        />
      </label>
      <p className="m-0 -mt-2 text-[13px] text-soft">
        Write a gap as <code>[[what belongs here]]</code>. The answer fills a gap only from its sources.
      </p>
      {taken && words.format.trim() && (
        <section aria-label="Check the format" className="rounded border border-line p-4 text-[13px]">
          <p className="m-0">
            Taken out: {count(taken.names, "name")}, {count(taken.dates, "date")}, {count(taken.amounts, "amount")} and{" "}
            {count(taken.numbers, "other number")}.
          </p>
          <p className="m-0 mt-1 text-warn">
            {taken.hindi
              ? "This file holds Hindi. There our code finds only names after a title such as श्री, so others may still be here."
              : "Our code can miss a name, and it can't see what a story gives away."}
          </p>
          <div className="mt-3 max-h-96 overflow-y-auto rounded bg-side p-3 text-sm">
            <Wording text={words.format} />
          </div>
          <label className="mt-3 flex items-center gap-2">
            <input type="checkbox" checked={checked} onChange={(e) => setChecked(e.target.checked)} />I read it. It
            names nobody and gives nothing away about the matter.
          </label>
        </section>
      )}
      {save.error && (
        <SaveProblem code={status(save.error)}>
          <ErrorNote error={save.error} />
        </SaveProblem>
      )}
      <div className="flex gap-2">
        <Button type="submit" disabled={!words.name.trim() || !words.text.trim() || unread || save.isPending}>
          Save
        </Button>
        <Button quiet onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function SaveProblem({ code, children }: { code: number; children: React.ReactNode }) {
  const says = {
    409: "You have another skill with this name. Give this one a different name.",
    400: "It could not be saved. Look for a gap that is not closed with ]], or for more skills than you can keep.",
  }[code];
  if (!says) return children;
  return (
    <p role="alert" className="m-0 text-[13px] text-warn">
      {says}
    </p>
  );
}
