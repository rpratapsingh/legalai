import {
  agents,
  core,
  type Draft,
  type DraftParagraph,
  type DraftParagraphHistory,
  type DraftSection,
  type DraftSource,
  type DraftSummary,
  type LibraryLine,
  type Matter,
  read,
  type SectionVersions,
  type Source,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { canEdit, gone } from "./data";
import { ExportButtons } from "./export";
import { day } from "./format";
import { Wording } from "./library";
import { Files } from "./tables";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, Field, Label, type Look, Panel, ErrorNote, Waiting } from "./ui";

const newId = () => crypto.randomUUID();
const area = "block w-full rounded border border-line bg-page p-2 text-sm leading-relaxed text-ink";
const open = (b: DraftParagraph) => b.kind === "check" && !b.confirmed;
const gap = (b: DraftParagraph) => b.text.includes("[[");
const busy = (s: DraftSection) => s.status === "queued" || s.status === "writing";

export function Drafts({ matter }: { matter: Matter }) {
  const [making, setMaking] = useState(false);
  const list = useQuery<DraftSummary[]>({
    queryKey: ["drafts", matter.id],
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/drafts", { params: { path: { matterId: matter.id } } }))).drafts,
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.some((d) => d.working) ? 3000 : false),
  });
  if (making) return <NewDraft matter={matter} onCancel={() => setMaking(false)} />;
  return (
    <>
      <div className="mb-4 flex items-start justify-between gap-4">
        <p className="m-0 text-soft">
          Write from one of your firm's templates. Facts come from this matter's files, and each one opens at its
          source.
        </p>
        {canEdit(matter) && <Button onClick={() => setMaking(true)}>New draft</Button>}
      </div>
      {list.isPending && <Waiting>Loading drafts…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-soft">No drafts yet.</p>}
      {!!list.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {list.data.map((d) => (
            <li key={d.id}>
              <Link
                to="/matters/$matterId/drafts/$draftId"
                params={{ matterId: matter.id, draftId: d.id }}
                className="flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
              >
                <span className="min-w-0">
                  <span className="block truncate font-medium">{d.title}</span>
                  <span className="text-[13px] text-soft">
                    From {d.template} · {day(d.createdAt)}
                  </span>
                </span>
                <State working={d.working} ready={d.ready} written={d.written} open={d.open} />
              </Link>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

const State = ({
  working,
  ready,
  written,
  open: n,
}: {
  working: boolean;
  ready: boolean;
  written: boolean;
  open: number;
}) =>
  working ? (
    <Label look="open">Writing…</Label>
  ) : ready ? (
    <Label look="ok">Ready</Label>
  ) : !written ? (
    <Label>Outline</Label>
  ) : n > 0 ? (
    <Label look="warn">{n} to settle</Label>
  ) : (
    <Label look="open">Nothing open</Label>
  );

function NewDraft({ matter, onCancel }: { matter: Matter; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const templates = useQuery<LibraryLine[]>({
    queryKey: ["library"],
    queryFn: async () => (await read(core.GET("/v1/library"))).items,
  });
  const offered = (templates.data ?? []).filter((t) => t.kind === "template" && t.live && !t.retired);
  const [id] = useState(newId); // the same draft, however often it is sent
  const [title, setTitle] = useState("");
  const [template, setTemplate] = useState("");
  const [files, setFiles] = useState<string[]>([]);
  const create = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/drafts", {
          params: { path: { matterId: matter.id } },
          body: { id, title: title.trim(), templateId: template, ...(files.length ? { fileIds: files } : {}) },
        }),
      ),
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: ["drafts", matter.id] });
      void go({ to: "/matters/$matterId/drafts/$draftId", params: { matterId: matter.id, draftId: id } });
    },
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        create.mutate();
      }}
    >
      <h2 className="m-0 mb-4 text-lg font-semibold">New draft</h2>
      <Field
        label="Name"
        value={title}
        maxLength={200}
        onChange={(e) => setTitle(e.target.value)}
        placeholder="For example: Notice to the tenant"
      />
      <Eyebrow as="h3" className="mt-6 mb-2">
        Template
      </Eyebrow>
      {templates.isPending && <Waiting>Loading templates…</Waiting>}
      {templates.error && <ErrorNote error={templates.error} retry={() => void templates.refetch()} />}
      {templates.data && offered.length === 0 && (
        <p className="m-0 text-soft">
          Your firm has no approved template yet. Suggest one in the{" "}
          <Link to="/library" className="text-ink">
            firm library
          </Link>
          .
        </p>
      )}
      <ul className="m-0 list-none p-0">
        {offered.map((t) => (
          <li key={t.id}>
            <label className="flex cursor-pointer items-start gap-2 border-t border-line px-1 py-2 hover:bg-side">
              <input
                type="radio"
                name="template"
                className="mt-1 accent-act"
                checked={template === t.id}
                onChange={() => setTemplate(t.id)}
              />
              <span>
                <span className="block font-medium">{t.title}</span>
                <span className="text-[13px] text-soft">{t.about}</span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      <Eyebrow as="h3" className="mt-6 mb-2">
        Files to draw on
      </Eyebrow>
      <p className="m-0 mb-2 text-[13px] text-soft">Choose none to use every file in the matter.</p>
      <Files matterId={matter.id} chosen={files} onChange={setFiles} />
      {create.error && <ErrorNote error={create.error} />}
      <div className="mt-6 flex items-center gap-3">
        <Button type="submit" disabled={!title.trim() || !template || create.isPending}>
          Show the outline
        </Button>
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        <span className="text-[13px] text-soft">Nothing is written yet.</span>
      </div>
    </form>
  );
}

export function DraftView({ matter, draftId }: { matter: Matter; draftId: string }) {
  const cache = useQueryClient();
  const params = { path: { draftId } };
  const key = ["draft", draftId];
  const draft = useQuery<Draft>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/drafts/{draftId}", { params })),
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.working ? 2000 : false),
  });
  const [source, setSource] = useState<DraftSource>();
  const [planning, setPlanning] = useState(false);
  const [past, setPast] = useState<DraftSection>();
  const settle = () => cache.invalidateQueries({ queryKey: key });
  const write = useMutation({
    mutationFn: (sections?: string[]) =>
      read(
        agents.POST("/v1/drafts/{draftId}/write", { params, body: { id: newId(), ...(sections ? { sections } : {}) } }),
      ),
    onSuccess: settle,
  });
  const stop = useMutation({
    mutationFn: () => read(agents.POST("/v1/drafts/{draftId}/stop", { params })),
    onSuccess: settle,
  });
  const ready = useMutation({
    mutationFn: (on: boolean) => read(agents.PUT("/v1/drafts/{draftId}/ready", { params, body: { ready: on } })),
    onSettled: settle,
  });
  if (draft.isPending)
    return (
      <div className="p-9">
        <Waiting>Opening the draft…</Waiting>
      </div>
    );
  if (draft.error)
    return (
      <div className="p-9">
        <ErrorNote error={draft.error} retry={() => void draft.refetch()} />
      </div>
    );
  const d = draft.data,
    edit = canEdit(matter);
  const left = d.sections.filter((s) => s.status === "planned" || s.status === "failed" || s.status === "stopped");
  const writing = d.sections.some(busy),
    written = d.sections.some((s) => s.paragraphs.length > 0);
  const marks = d.sections.flatMap((s) => s.paragraphs.filter(open));
  const jump = (id: string) => document.getElementById(id)?.scrollIntoView({ block: "center", behavior: "smooth" });
  return (
    <div className="flex min-h-0 flex-1">
      <nav
        aria-label="Outline"
        className="hidden w-[210px] shrink-0 overflow-y-auto border-r border-line px-4 py-5 lg:block"
      >
        <Eyebrow className="mb-2">Outline</Eyebrow>
        <ol className="m-0 list-none p-0 text-[13px]">
          {d.sections.map((s) => {
            const n = s.paragraphs.filter(open).length;
            return (
              <li key={s.id}>
                <button
                  type="button"
                  onClick={() => jump(`s-${s.id}`)}
                  className="flex w-full cursor-pointer items-start justify-between gap-2 border-0 bg-transparent px-0 py-1.5 text-left text-ink hover:underline"
                >
                  <span>{s.heading}</span>
                  {busy(s) ? (
                    <span className="text-soft">…</span>
                  ) : (
                    n > 0 && (
                      <span className="shrink-0 rounded bg-warn-bg px-1 text-xs text-warn" title={`${n} to settle`}>
                        {n}
                        <span className="sr-only"> to settle</span>
                      </span>
                    )
                  )}
                </button>
              </li>
            );
          })}
        </ol>
      </nav>
      <main className="min-w-0 flex-1 overflow-y-auto px-5 py-5 md:px-9">
        <div className="mx-auto max-w-[760px]">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <h2 className="m-0 flex flex-wrap items-center gap-2 text-lg font-semibold">
                {d.title}
                <State working={writing} ready={d.ready} written={written} open={d.open} />
              </h2>
              <p className="m-0 text-[13px] text-soft">
                From {d.template} ·{" "}
                {d.files.length
                  ? `draws on ${d.files.length === 1 ? d.files[0]!.name : `${d.files.length} files`}`
                  : "draws on every file in the matter"}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {written && !writing && <WordFile draft={d} />}
              {edit && (
                <>
                  {!planning && !writing && (
                    <Button quiet onClick={() => setPlanning(true)}>
                      Change the outline
                    </Button>
                  )}
                  {writing ? (
                    <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>
                      Stop
                    </Button>
                  ) : (
                    left.length > 0 &&
                    !planning && (
                      <Button disabled={write.isPending} onClick={() => write.mutate(undefined)}>
                        {written
                          ? `Write ${left.length === 1 ? "the missing section" : `the ${left.length} missing sections`}`
                          : "Write it"}
                      </Button>
                    )
                  )}
                  {written &&
                    !left.length &&
                    !writing &&
                    (d.ready ? (
                      <Button quiet disabled={ready.isPending} onClick={() => ready.mutate(false)}>
                        Not ready after all
                      </Button>
                    ) : (
                      <Button disabled={d.open > 0 || ready.isPending} onClick={() => ready.mutate(true)}>
                        Mark as ready
                      </Button>
                    ))}
                </>
              )}
            </div>
          </div>
          {(write.error ?? stop.error ?? ready.error) && <ErrorNote error={write.error ?? stop.error ?? ready.error} />}
          {marks.length > 0 && !writing && (
            <div className="mt-4 flex flex-wrap items-center gap-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
              <span>
                {marks.length === 1 ? "One place needs you" : `${marks.length} places need you`} before this is ready.
              </span>
              <Button quiet onClick={() => jump(`b-${marks[0]!.id}`)}>
                Go to the first
              </Button>
            </div>
          )}
          {planning ? (
            <Outline draft={d} onClose={() => setPlanning(false)} onSaved={settle} />
          ) : (
            d.sections.map((s) => (
              <SectionView
                key={s.id}
                section={s}
                edit={edit && !writing}
                searching={d.searching}
                onSource={setSource}
                onPast={() => setPast(s)}
                onChanged={settle}
                onAgain={() => write.mutate([s.id])}
              />
            ))
          )}
        </div>
      </main>
      {source ? (
        <SourcePanel matterId={matter.id} source={asSource(source)} onClose={() => setSource(undefined)} />
      ) : (
        past && (
          <Versions
            key={past.id}
            section={d.sections.find((s) => s.id === past.id) ?? past}
            edit={edit && !writing}
            onClose={() => setPast(undefined)}
            onChanged={settle}
          />
        )
      )}
    </div>
  );
}

/** One that is not ready says so in the file, too. */
function WordFile({ draft: d }: { draft: Draft }) {
  const [sources, setSources] = useState(true);
  return (
    <span className="flex flex-wrap items-center gap-2">
      <label className="flex items-center gap-1.5 text-[13px] text-soft">
        <input
          type="checkbox"
          className="accent-act"
          checked={sources}
          onChange={(e) => setSources(e.target.checked)}
        />
        With sources
      </label>
      <ExportButtons
        only="word"
        path={`/v1/drafts/${d.id}/export`}
        query={`sources=${sources}`}
        name={d.ready ? d.title : `${d.title} (not ready)`}
      />
    </span>
  );
}

const asSource = ({ quote: _, ...s }: DraftSource): Source => s;

function Outline({ draft, onClose, onSaved }: { draft: Draft; onClose: () => void; onSaved: () => Promise<unknown> }) {
  const [parts, setParts] = useState(() =>
    draft.sections.map((s) => ({ id: s.id, heading: s.heading, ask: s.ask, fixed: !!s.template })),
  );
  const save = useMutation({
    mutationFn: () =>
      read(
        agents.PUT("/v1/drafts/{draftId}/outline", {
          params: { path: { draftId: draft.id } },
          body: { sections: parts.map(({ id, heading, ask }) => ({ id, heading: heading.trim(), ask: ask.trim() })) },
        }),
      ),
    onSuccess: async () => {
      await onSaved();
      onClose();
    },
  });
  const at = (i: number, more: Partial<(typeof parts)[number]>) =>
    setParts(parts.map((p, n) => (n === i ? { ...p, ...more } : p)));
  const move = (i: number, by: number) => {
    const next = [...parts];
    const [one] = next.splice(i, 1);
    next.splice(i + by, 0, one!);
    setParts(next);
  };
  return (
    <form
      className="mt-5"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <ol className="m-0 flex list-none flex-col gap-3 p-0">
        {parts.map((p, i) => (
          <li key={p.id} className="rounded border border-line p-3">
            <Field
              label={`Section ${i + 1}`}
              value={p.heading}
              maxLength={200}
              onChange={(e) => at(i, { heading: e.target.value })}
            />
            <label className="mt-2 block text-[13px] text-soft">
              {p.fixed ? "Anything to add to the template's words, optional" : "What it should say"}
              <textarea
                rows={2}
                maxLength={2000}
                value={p.ask}
                onChange={(e) => at(i, { ask: e.target.value })}
                className={`${area} mt-1`}
              />
            </label>
            <div className="mt-2 flex gap-2">
              <Button quiet disabled={i === 0} aria-label={`Move section ${i + 1} up`} onClick={() => move(i, -1)}>
                Up
              </Button>
              <Button
                quiet
                disabled={i === parts.length - 1}
                aria-label={`Move section ${i + 1} down`}
                onClick={() => move(i, 1)}
              >
                Down
              </Button>
              <Button
                quiet
                disabled={parts.length === 1}
                aria-label={`Take out section ${i + 1}`}
                onClick={() => setParts(parts.filter((_, n) => n !== i))}
              >
                Take out
              </Button>
            </div>
          </li>
        ))}
      </ol>
      {save.error && <ErrorNote error={save.error} />}
      <div className="mt-4 flex flex-wrap gap-2">
        <Button type="submit" disabled={save.isPending || parts.some((p) => !p.heading.trim())}>
          Save the outline
        </Button>
        <Button
          quiet
          disabled={parts.length >= 60}
          onClick={() => setParts([...parts, { id: newId(), heading: "", ask: "", fixed: false }])}
        >
          Add a section
        </Button>
        <Button quiet onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

function SectionView({
  section: s,
  edit,
  searching,
  onSource,
  onPast,
  onChanged,
  onAgain,
}: {
  section: DraftSection;
  edit: boolean;
  searching?: string;
  onSource: (s: DraftSource) => void;
  onPast: () => void;
  onChanged: () => Promise<unknown>;
  onAgain: () => void;
}) {
  const [adding, setAdding] = useState(false);
  const [words, setWords] = useState("");
  const [sure, setSure] = useState(false);
  const last = s.paragraphs[s.paragraphs.length - 1];
  const add = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/draft-sections/{sectionId}/paragraphs", {
          params: { path: { sectionId: s.id } },
          body: { id: newId(), text: words.trim(), ...(last ? { after: last.id } : {}) },
        }),
      ),
    onSuccess: async () => {
      setAdding(false);
      setWords("");
      await onChanged();
    },
  });
  return (
    <section id={`s-${s.id}`} aria-label={s.heading} className="mt-7">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="m-0 text-[15px] font-semibold">
          <Wording as="span" text={s.heading} />
        </h3>
        <span className="flex items-center gap-3 text-[13px]">
          {s.version > 1 && (
            <button
              type="button"
              onClick={onPast}
              className="cursor-pointer border-0 bg-transparent p-0 text-soft hover:underline"
            >
              Earlier versions
            </button>
          )}
          {edit &&
            s.paragraphs.length > 0 &&
            (sure ? (
              <span className="flex items-center gap-2">
                <span className="text-soft">Your changes stay under earlier versions.</span>
                <Button
                  quiet
                  onClick={() => {
                    setSure(false);
                    onAgain();
                  }}
                >
                  Write again
                </Button>
                <Button quiet onClick={() => setSure(false)}>
                  Cancel
                </Button>
              </span>
            ) : (
              <button
                type="button"
                onClick={() => setSure(true)}
                className="cursor-pointer border-0 bg-transparent p-0 text-soft hover:underline"
              >
                Write again…
              </button>
            ))}
        </span>
      </div>
      {s.heading.includes("[[") && (
        <p className="m-0 mt-1 text-[13px] text-warn">The heading has a gap. Fill it under “Change the outline”.</p>
      )}
      {busy(s) && (
        <Waiting>{s.status === "queued" ? "Waiting to be written…" : "Reading the files and writing…"}</Waiting>
      )}
      {!busy(s) && s.paragraphs.length === 0 && (
        <div className="mt-2 border-l-2 border-line pl-3 text-soft">
          {s.template ? (
            <Wording text={s.template} />
          ) : (
            <p className="m-0">{s.ask || "This section has no words yet."}</p>
          )}
        </div>
      )}
      {s.note && (
        <p className={`m-0 mt-2 text-[13px] ${s.status === "failed" ? "text-warn" : "text-soft"}`}>{s.note}</p>
      )}
      {s.paragraphs.length > 0 && (
        <div className={busy(s) ? "opacity-50" : ""}>
          {s.paragraphs.map((b) => (
            <ParagraphView
              key={b.id}
              paragraph={b}
              edit={edit}
              searching={searching === b.id}
              onSource={onSource}
              onChanged={onChanged}
            />
          ))}
        </div>
      )}
      {s.leftOut > 0 && !busy(s) && (
        <p className="m-0 mt-2 text-[13px] text-soft">
          {s.leftOut === 1 ? "One suggestion was" : `${s.leftOut} suggestions were`} left out: the quote or the source
          did not hold up.
        </p>
      )}
      {edit &&
        !busy(s) &&
        (adding ? (
          <form
            className="mt-2"
            onSubmit={(e) => {
              e.preventDefault();
              add.mutate();
            }}
          >
            <textarea
              aria-label={`New paragraph in ${s.heading}`}
              autoFocus
              rows={3}
              maxLength={20000}
              value={words}
              onChange={(e) => setWords(e.target.value)}
              className={area}
            />
            {add.error && <ErrorNote error={add.error} />}
            <div className="mt-2 flex gap-2">
              <Button type="submit" disabled={!words.trim() || add.isPending}>
                Add
              </Button>
              <Button quiet onClick={() => setAdding(false)}>
                Cancel
              </Button>
            </div>
          </form>
        ) : (
          <button
            type="button"
            onClick={() => setAdding(true)}
            className="mt-2 cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft hover:underline"
          >
            Add a paragraph
          </button>
        ))}
    </section>
  );
}

const looks: Record<DraftParagraph["kind"], { text: string; look: Look }> = {
  template: { text: "Template", look: "plain" },
  sourced: { text: "Sourced", look: "ok" },
  check: { text: "Check this", look: "warn" },
  lawyer: { text: "Written by a lawyer", look: "plain" },
};

function ParagraphView({
  paragraph: b,
  edit,
  searching,
  onSource,
  onChanged,
}: {
  paragraph: DraftParagraph;
  edit: boolean;
  searching: boolean;
  onSource: (s: DraftSource) => void;
  onChanged: () => Promise<unknown>;
}) {
  const params = { path: { paragraphId: b.id } };
  const [words, setWords] = useState<string>();
  const [past, setPast] = useState(false);
  const change = useMutation({
    mutationFn: (body: { action: "edited" | "confirmed" | "reopened" | "removed"; text?: string }) =>
      read(agents.PUT("/v1/draft-paragraphs/{paragraphId}", { params, body })),
    onSuccess: async () => {
      setWords(undefined);
      await onChanged();
    },
  });
  const find = useMutation({
    mutationFn: () => read(agents.POST("/v1/draft-paragraphs/{paragraphId}/source", { params, body: { id: newId() } })),
    onSuccess: onChanged,
  });
  const history = useQuery<DraftParagraphHistory>({
    queryKey: ["draft-paragraph", b.id, b.text, b.confirmed],
    enabled: past,
    queryFn: () => read(agents.GET("/v1/draft-paragraphs/{paragraphId}", { params })),
  });
  const small =
    "cursor-pointer border-0 bg-transparent p-0 text-soft hover:underline disabled:cursor-default disabled:no-underline disabled:opacity-60";
  const state = open(b)
    ? looks.check
    : b.kind === "check"
      ? { text: "Confirmed by a lawyer", look: "ok" as Look }
      : looks[b.kind];
  return (
    <div
      id={`b-${b.id}`}
      role="group"
      aria-label={state.text}
      className={`mt-2 border-l-2 py-1 pl-3 ${open(b) ? "border-warn" : "border-line"}`}
    >
      {words === undefined ? (
        <div className="text-[15px] leading-relaxed">
          <Wording text={b.text} />
        </div>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            change.mutate({ action: "edited", text: words.trim() });
          }}
        >
          <textarea
            aria-label="The words"
            autoFocus
            rows={Math.min(12, 2 + Math.ceil(words.length / 90))}
            maxLength={20000}
            value={words}
            onChange={(e) => setWords(e.target.value)}
            className={area}
          />
          {b.sources.length > 0 && (
            <p className="m-0 mt-1 text-[13px] text-soft">
              Your words replace these, so the source no longer stands under them. You can look for one again.
            </p>
          )}
          <div className="mt-2 flex gap-2">
            <Button type="submit" disabled={!words.trim() || change.isPending}>
              Save
            </Button>
            <Button quiet onClick={() => setWords(undefined)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]">
        <Label look={state.look}>{state.text}</Label>
        {b.sources.map((s, i) => (
          <button
            key={i}
            type="button"
            title={s.quote}
            onClick={() => onSource(s)}
            className="cursor-pointer border-0 bg-transparent p-0 text-left text-link hover:underline"
          >
            {s.title}
            {s.kind === "file" ? `, page ${s.page}` : s.paragraph > 0 ? `, para ${s.paragraph}` : ""}
          </button>
        ))}
        {open(b) && b.note && <span className="text-warn">{b.note}</span>}
        {edit && words === undefined && (
          <>
            {open(b) && !gap(b) && (
              <button
                type="button"
                className={small}
                disabled={change.isPending}
                onClick={() => change.mutate({ action: "confirmed" })}
              >
                It is right
              </button>
            )}
            {b.kind === "check" && b.confirmed && (
              <button
                type="button"
                className={small}
                disabled={change.isPending}
                onClick={() => change.mutate({ action: "reopened" })}
              >
                Undo
              </button>
            )}
            <button type="button" className={small} onClick={() => setWords(b.text)}>
              {gap(b) ? "Fill it in" : "Edit"}
            </button>
            {(b.kind === "check" || b.kind === "lawyer") && !gap(b) && (
              <button
                type="button"
                className={small}
                disabled={searching || find.isPending}
                onClick={() => find.mutate()}
              >
                {searching ? "Looking for a source…" : "Find a source"}
              </button>
            )}
            <button
              type="button"
              className={small}
              disabled={change.isPending}
              onClick={() => change.mutate({ action: "removed" })}
            >
              Take out
            </button>
          </>
        )}
        <button type="button" aria-expanded={past} className={small} onClick={() => setPast(!past)}>
          History
        </button>
      </div>
      {(change.error ?? find.error) && <ErrorNote error={change.error ?? find.error} />}
      {past &&
        (history.isPending ? (
          <Waiting>Loading…</Waiting>
        ) : history.error ? (
          <ErrorNote error={history.error} />
        ) : (
          <ul className="m-0 mt-1 list-none p-0 text-[13px] text-soft">
            {history.data.edits.length === 0 && <li>Nobody has changed this.</li>}
            {history.data.edits.map((e) => (
              <li key={e.at} className="border-t border-line py-1">
                {said[e.action]} by {e.mine ? "you" : "a colleague"}, {day(e.at)}
                {e.before && (
                  <>
                    . Before: <span className="whitespace-pre-line">{e.before}</span>
                  </>
                )}
              </li>
            ))}
          </ul>
        ))}
    </div>
  );
}
const said: Record<DraftParagraphHistory["edits"][number]["action"], string> = {
  edited: "Changed",
  confirmed: "Confirmed",
  reopened: "Opened again",
  removed: "Taken out",
  added: "Added",
};

function Versions({
  section,
  edit,
  onClose,
  onChanged,
}: {
  section: DraftSection;
  edit: boolean;
  onClose: () => void;
  onChanged: () => Promise<unknown>;
}) {
  const cache = useQueryClient();
  const params = { path: { sectionId: section.id } };
  const key = ["section-versions", section.id, section.version];
  const list = useQuery<SectionVersions>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/draft-sections/{sectionId}/versions", { params })),
  });
  const use = useMutation({
    mutationFn: (version: number) =>
      read(agents.PUT("/v1/draft-sections/{sectionId}/versions", { params, body: { version } })),
    onSuccess: async () => {
      await onChanged();
      await cache.invalidateQueries({ queryKey: ["section-versions", section.id] });
    },
  });
  return (
    <Panel
      label="Earlier versions"
      onClose={onClose}
      title={<h2 className="m-0 text-[15px] font-semibold">{section.heading}</h2>}
    >
      {list.isPending && <Waiting>Loading versions…</Waiting>}
      {(list.error ?? use.error) && <ErrorNote error={list.error ?? use.error} />}
      {list.data?.versions.map((v) => (
        <section key={v.version} aria-label={`Version ${v.version}`} className="mt-4 border-t border-line pt-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[13px]">
              <span className="font-medium">Version {v.version}</span>{" "}
              <span className="text-soft">{day(v.madeAt)}</span>
            </span>
            {v.inUse ? (
              <Label look="open">In use</Label>
            ) : (
              edit && (
                <Button quiet disabled={use.isPending} onClick={() => use.mutate(v.version)}>
                  Use this one
                </Button>
              )
            )}
          </div>
          <div className="mt-2 flex flex-col gap-2 text-[13px]">
            {v.paragraphs.map((b) => (
              <Wording key={b.id} text={b.text} />
            ))}
          </div>
        </section>
      ))}
    </Panel>
  );
}
