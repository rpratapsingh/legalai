import {
  agents,
  ApiError,
  type CellDetail,
  type ColumnQuestion,
  core,
  type Project,
  type ProposedTable,
  read,
  type ReviewTable,
  type Source,
  type TableCell,
  type TableSuggestions,
  type TableSummary,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { canEdit } from "./data";
import { ExportButtons } from "./export";
import { day } from "./format";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, Field, Label, type Look, Panel, Problem, Waiting } from "./ui";

type ColumnKind = ColumnQuestion["kind"];
const kindNames: Record<ColumnKind, string> = {
  text: "Short text",
  yes_no: "Yes or no",
  date: "Date",
  amount: "Amount",
  choice: "One of a list",
};
const count = (n: number, one: string) => `${n.toLocaleString("en-IN")} ${n === 1 ? one : `${one}s`}`;
const newId = () => crypto.randomUUID();

/** One answer in the way a lawyer writes it. Text is left alone. */
export function inWords(kind: ColumnKind, answer: string): string {
  return answer
    .split("\n")
    .map((a) => {
      if (kind === "date" && /^\d{4}-\d{2}-\d{2}$/.test(a)) return day(`${a}T00:00:00`);
      const m = kind === "amount" ? /^([A-Z]{3}) (\d+(?:\.\d+)?)$/.exec(a) : null;
      return m
        ? `${({ INR: "₹", USD: "US$", EUR: "€", GBP: "£" } as Record<string, string>)[m[1]!] ?? `${m[1]} `}${Number(m[2]).toLocaleString(m[1] === "INR" ? "en-IN" : "en-US")}`
        : a;
    })
    .join("\n");
}

const states: Record<TableCell["status"], { text: string; look: Look }> = {
  queued: { text: "Waiting", look: "plain" },
  reading: { text: "Reading…", look: "open" },
  found: { text: "Found", look: "ok" },
  not_found: { text: "Not found in this file", look: "plain" },
  check: { text: "Check this", look: "warn" },
  failed: { text: "Not read", look: "gap" },
  stopped: { text: "Stopped", look: "plain" },
};
const unfinished = (c: TableCell) => !c.confirmed && (c.status === "failed" || c.status === "stopped");
export const toCheck = (c: TableCell) => !c.confirmed && (c.status === "check" || unfinished(c));

export function Tables({ project }: { project: Project }) {
  const [making, setMaking] = useState(false);
  const list = useQuery<TableSummary[]>({
    queryKey: ["tables", project.id],
    queryFn: async () =>
      (await read(agents.GET("/v1/projects/{projectId}/tables", { params: { path: { projectId: project.id } } })))
        .tables,
    refetchInterval: (q) => (q.state.data?.some((t) => t.working) ? 3000 : false),
  });
  if (making) return <NewTable project={project} onCancel={() => setMaking(false)} />;
  return (
    <>
      <div className="mb-4 flex items-start justify-between gap-4">
        <p className="m-0 text-soft">
          Ask the same questions of many files. Every answer opens at its place in the file.
        </p>
        {canEdit(project) && <Button onClick={() => setMaking(true)}>New table</Button>}
      </div>
      {list.isPending && <Waiting>Loading tables…</Waiting>}
      {list.error && <Problem error={list.error} retry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-soft">No tables yet.</p>}
      {!!list.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {list.data.map((t) => (
            <li key={t.id}>
              <Link
                to="/projects/$projectId/tables/$tableId"
                params={{ projectId: project.id, tableId: t.id }}
                className="flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
              >
                <span className="min-w-0">
                  <span className="block truncate font-medium">{t.title}</span>
                  <span className="text-[13px] text-soft">
                    {count(t.files, "file")} · {count(t.columns, "question")} · {day(t.createdAt)}
                  </span>
                </span>
                {t.working ? (
                  <Label look="open">
                    {t.read} of {t.cells} read
                  </Label>
                ) : t.toCheck > 0 ? (
                  <Label look="warn">{t.toCheck} to check</Label>
                ) : (
                  <Label look="ok">Read</Label>
                )}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

const useSuggestions = () =>
  useQuery<TableSuggestions>({
    queryKey: ["table-suggestions"],
    staleTime: Infinity,
    queryFn: () => read(agents.GET("/v1/table-suggestions")),
  });
const useFiles = (projectId: string) =>
  useQuery({
    queryKey: ["documents", projectId],
    queryFn: async () =>
      (await read(core.GET("/v1/projects/{projectId}/documents", { params: { path: { projectId } } }))).documents,
  });

/** Writes a question of one's own. */
function OwnQuestion({ onAdd }: { onAdd: (q: ColumnQuestion) => void }) {
  const [title, setTitle] = useState("");
  const [question, setQuestion] = useState("");
  const [kind, setKind] = useState<ColumnKind>("text");
  const [list, setList] = useState("");
  const choices = [
    ...new Set(
      list
        .split(",")
        .map((c) => c.trim())
        .filter(Boolean),
    ),
  ];
  const ready = title.trim() && question.trim() && (kind !== "choice" || choices.length >= 2);
  return (
    <div className="mt-3 grid gap-3 rounded border border-line p-3 md:grid-cols-[1fr_2fr_auto_auto] md:items-end">
      <Field label="Column name" value={title} maxLength={80} onChange={(e) => setTitle(e.target.value)} />
      <Field label="Question" value={question} maxLength={500} onChange={(e) => setQuestion(e.target.value)} />
      <label className="block text-[13px] text-soft">
        Answer
        <select
          value={kind}
          onChange={(e) => setKind(e.target.value as ColumnKind)}
          className="mt-1 block rounded border border-line bg-page px-2 py-2 text-sm text-ink"
        >
          {(Object.keys(kindNames) as ColumnKind[]).map((k) => (
            <option key={k} value={k}>
              {kindNames[k]}
            </option>
          ))}
        </select>
      </label>
      <Button
        quiet
        disabled={!ready}
        onClick={() => {
          onAdd({ title: title.trim(), question: question.trim(), kind, ...(kind === "choice" ? { choices } : {}) });
          setTitle("");
          setQuestion("");
          setList("");
          setKind("text");
        }}
      >
        Add question
      </Button>
      {kind === "choice" && (
        <div className="md:col-span-4">
          <Field label="The list, with commas between" value={list} onChange={(e) => setList(e.target.value)} />
        </div>
      )}
    </div>
  );
}

export function Files({
  projectId,
  without = [],
  chosen,
  onChange,
}: {
  projectId: string;
  without?: string[];
  chosen: string[];
  onChange: (ids: string[]) => void;
}) {
  const files = useFiles(projectId);
  const all = (files.data ?? []).filter((f) => f.status === "ready" && !without.includes(f.id));
  const left = (files.data ?? []).filter((f) => f.status !== "ready").length;
  if (files.isPending) return <Waiting>Loading files…</Waiting>;
  if (files.error) return <Problem error={files.error} retry={() => void files.refetch()} />;
  return (
    <>
      {all.length === 0 ? (
        <p className="m-0 text-soft">There are no {without.length ? "other " : ""}files that can be read yet.</p>
      ) : (
        <>
          <label className="flex items-center gap-2 text-[13px]">
            <input
              type="checkbox"
              className="accent-act"
              checked={chosen.length === all.length}
              onChange={(e) => onChange(e.target.checked ? all.map((f) => f.id) : [])}
            />
            All {count(all.length, "file")}
          </label>
          <ul className="m-0 mt-1 max-h-[220px] list-none overflow-y-auto border-y border-line p-0">
            {all.map((f) => (
              <li key={f.id}>
                <label className="flex items-center gap-2 px-1 py-1 text-[13px]">
                  <input
                    type="checkbox"
                    className="accent-act"
                    checked={chosen.includes(f.id)}
                    onChange={(e) =>
                      onChange(e.target.checked ? [...chosen, f.id] : chosen.filter((id) => id !== f.id))
                    }
                  />
                  <span className="min-w-0 truncate">{f.name}</span>
                  <span className="text-soft">{count(f.pages, "page")}</span>
                </label>
              </li>
            ))}
          </ul>
        </>
      )}
      {left > 0 && <p className="m-0 mt-1 text-[13px] text-soft">{count(left, "file")} not ready, so not listed.</p>}
    </>
  );
}

/** Says how much reading a table means before it starts. */
export function readings(
  files: number,
  questions: number,
  limits?: TableSuggestions,
): { text: string; tooMany: boolean } {
  const n = files * questions;
  const tooMany = !!limits && (files > limits.files || questions > limits.columns || n > limits.cells);
  return {
    tooMany,
    text: tooMany
      ? `One table holds up to ${limits.files} files, ${limits.columns} questions and ${limits.cells.toLocaleString("en-IN")} readings. This would be ${n.toLocaleString("en-IN")}.`
      : `${count(files, "file")}, ${count(questions, "question")}: ${count(n, "reading")}.`,
  };
}

function NewTable({ project, onCancel }: { project: Project; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const suggestions = useSuggestions();
  const [id] = useState(newId); // the same table, however often it is sent
  const [title, setTitle] = useState("");
  const [picked, setPicked] = useState<ColumnQuestion[]>([]);
  const [files, setFiles] = useState<string[]>([]);
  const offered = suggestions.data?.byKind[project.kind] ?? [];
  const has = (q: ColumnQuestion) => picked.some((p) => p.question === q.question);
  const toggle = (q: ColumnQuestion) =>
    setPicked(has(q) ? picked.filter((p) => p.question !== q.question) : [...picked, q]);
  const create = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/projects/{projectId}/tables", {
          params: { path: { projectId: project.id } },
          body: { id, title: title.trim(), columns: picked, documents: files },
        }),
      ),
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: ["tables", project.id] });
      void go({ to: "/projects/$projectId/tables/$tableId", params: { projectId: project.id, tableId: id } });
    },
  });
  const size = readings(files.length, picked.length, suggestions.data);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        create.mutate();
      }}
    >
      <h2 className="m-0 mb-4 text-lg font-semibold">New table</h2>
      <Field
        label="Name"
        value={title}
        maxLength={120}
        onChange={(e) => setTitle(e.target.value)}
        placeholder="For example: Leases"
      />
      <Eyebrow as="h3" className="mt-6 mb-2">
        Questions
      </Eyebrow>
      {suggestions.isPending && <Waiting>Loading suggestions…</Waiting>}
      {suggestions.error && <Problem error={suggestions.error} retry={() => void suggestions.refetch()} />}
      <div className="flex flex-wrap gap-2">
        {offered.map((q) => (
          <button
            key={q.question}
            type="button"
            aria-pressed={has(q)}
            title={q.question}
            onClick={() => toggle(q)}
            className={`cursor-pointer rounded border px-2.5 py-1 text-[13px] ${has(q) ? "border-ink bg-side font-medium text-ink" : "border-line bg-page text-soft hover:bg-side"}`}
          >
            {q.title}
          </button>
        ))}
      </div>
      <OwnQuestion onAdd={(q) => setPicked([...picked, q])} />
      {picked.length > 0 && (
        <ol className="m-0 mt-3 list-none p-0 text-[13px]">
          {picked.map((q) => (
            <li
              key={q.title + q.question}
              className="flex items-baseline justify-between gap-3 border-t border-line py-1.5"
            >
              <span>
                <span className="font-medium">{q.title}</span>{" "}
                <span className="text-soft">
                  {q.question} · {kindNames[q.kind]}
                </span>
              </span>
              <Button quiet onClick={() => setPicked(picked.filter((p) => p !== q))}>
                Remove
              </Button>
            </li>
          ))}
        </ol>
      )}
      <Eyebrow as="h3" className="mt-6 mb-2">
        Files
      </Eyebrow>
      <Files projectId={project.id} chosen={files} onChange={setFiles} />
      {create.error && <Problem error={create.error} />}
      <div className="mt-6 flex flex-wrap items-center gap-3">
        <Button
          type="submit"
          disabled={!title.trim() || !picked.length || !files.length || size.tooMany || create.isPending}
        >
          Start reading
        </Button>
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        {picked.length > 0 && files.length > 0 && (
          <span className={`text-[13px] ${size.tooMany ? "text-warn" : "text-soft"}`}>{size.text}</span>
        )}
      </div>
    </form>
  );
}

export function TableView({ project, tableId }: { project: Project; tableId: string }) {
  const cache = useQueryClient();
  const params = { path: { tableId } };
  const key = ["table", tableId];
  const table = useQuery<ReviewTable>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/tables/{tableId}", { params })),
    refetchInterval: (q) => (q.state.data?.working ? 2000 : false),
  });
  const suggestions = useSuggestions();
  const [openId, setOpenId] = useState<string>();
  const [source, setSource] = useState<Source>();
  const [onlyCheck, setOnlyCheck] = useState(false);
  const [adding, setAdding] = useState<"question" | "files">();
  const [files, setFiles] = useState<string[]>([]);
  const settle = () => cache.invalidateQueries({ queryKey: key });
  const grow = useMutation({
    mutationFn: (more: { columns?: ColumnQuestion[]; documents?: string[] }) =>
      read(agents.POST("/v1/tables/{tableId}/fills", { params, body: { id: newId(), ...more } })),
    onSuccess: async () => {
      setAdding(undefined);
      setFiles([]);
      await settle();
    },
  });
  const stop = useMutation({
    mutationFn: () => read(agents.POST("/v1/tables/{tableId}/stop", { params })),
    onSuccess: settle,
  });
  if (table.isPending)
    return (
      <div className="p-9">
        <Waiting>Opening the table…</Waiting>
      </div>
    );
  if (table.error)
    return (
      <div className="p-9">
        <Problem error={table.error} retry={() => void table.refetch()} />
      </div>
    );
  const t = table.data,
    edit = canEdit(project);
  const at = new Map(t.cells.map((c) => [c.documentId + c.columnId, c]));
  const done = t.cells.filter((c) => c.status !== "queued" && c.status !== "reading").length;
  const doubt = t.cells.filter(toCheck).length,
    again = t.cells.filter(unfinished).length;
  const rows = onlyCheck
    ? t.rows.filter((r) =>
        t.columns.some((c) => {
          const x = at.get(r.documentId + c.id);
          return x && toCheck(x);
        }),
      )
    : t.rows;
  const open = t.cells.find((c) => c.id === openId);
  const head = "sticky top-0 z-10 border-b border-line bg-page px-3 py-2 text-left align-bottom font-medium";
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex min-w-0 flex-1 flex-col px-5 pt-5 md:px-9">
        <div className="flex flex-wrap items-center justify-between gap-3 pb-3">
          <div>
            <h2 className="m-0 text-lg font-semibold">{t.title}</h2>
            <p role="status" className="m-0 text-[13px] text-soft">
              {t.working
                ? `Reading: ${done} of ${t.cells.length} done`
                : `${count(t.rows.length, "file")}, ${count(t.columns.length, "question")}${doubt ? `, ${doubt} to check` : ""}`}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            <label className="flex items-center gap-1.5 text-soft">
              <input
                type="checkbox"
                className="accent-act"
                checked={onlyCheck}
                onChange={(e) => setOnlyCheck(e.target.checked)}
              />
              Only files with something to check
            </label>
            {edit && (
              <>
                <Button quiet onClick={() => setAdding(adding === "question" ? undefined : "question")}>
                  Add question
                </Button>
                <Button quiet onClick={() => setAdding(adding === "files" ? undefined : "files")}>
                  Add files
                </Button>
              </>
            )}
            <ExportButtons path={`/v1/tables/${tableId}/export`} name={t.title} />
            {edit && !t.working && again > 0 && (
              <Button disabled={grow.isPending} onClick={() => grow.mutate({})}>
                Read {again} again
              </Button>
            )}
            {edit && t.working && (
              <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>
                Stop
              </Button>
            )}
          </div>
        </div>
        {(grow.error ?? stop.error) && <Problem error={grow.error ?? stop.error} />}
        {adding === "question" && (
          <div className="pb-4">
            <OwnQuestion onAdd={(q) => grow.mutate({ columns: [q] })} />
            <p className="m-0 mt-1 text-[13px] text-soft">{readings(t.rows.length, 1, suggestions.data).text}</p>
          </div>
        )}
        {adding === "files" && (
          <div className="pb-4">
            <Files
              projectId={project.id}
              without={t.rows.map((r) => r.documentId)}
              chosen={files}
              onChange={setFiles}
            />
            <div className="mt-2 flex items-center gap-3">
              <Button disabled={!files.length || grow.isPending} onClick={() => grow.mutate({ documents: files })}>
                Read these files
              </Button>
              {files.length > 0 && (
                <span className="text-[13px] text-soft">
                  {readings(files.length, t.columns.length, suggestions.data).text}
                </span>
              )}
            </div>
          </div>
        )}
        <div className="min-h-0 flex-1 overflow-auto border-t border-line pb-6">
          <table className="border-separate border-spacing-0 text-[13px]">
            <thead>
              <tr>
                <th scope="col" className={`${head} left-0 z-20 w-[220px] min-w-[220px]`}>
                  File
                </th>
                {t.columns.map((c) => (
                  <th key={c.id} scope="col" title={c.question} className={`${head} w-[210px] min-w-[210px] border-l`}>
                    {c.title}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.documentId}>
                  <th
                    scope="row"
                    className="sticky left-0 border-b border-line bg-page px-3 py-2 text-left align-top font-normal"
                  >
                    <span className="block truncate" title={r.name}>
                      {r.name}
                    </span>
                    <span className="text-xs text-soft">{count(r.pages, "page")}</span>
                  </th>
                  {t.columns.map((c) => {
                    const x = at.get(r.documentId + c.id);
                    return (
                      <td
                        key={c.id}
                        className={`border-b border-l border-line p-0 align-top ${x && x.id === openId ? "bg-side shadow-[inset_2px_0_0_var(--color-act)]" : ""}`}
                      >
                        {x && (
                          <CellButton
                            cell={x}
                            kind={c.kind}
                            label={`${c.title}, ${r.name}`}
                            onOpen={() => {
                              setSource(undefined);
                              setOpenId(x.id);
                            }}
                          />
                        )}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
          {rows.length === 0 && <p className="text-soft">Nothing needs a check.</p>}
        </div>
      </main>
      {source ? (
        <SourcePanel projectId={project.id} source={source} onClose={() => setSource(undefined)} />
      ) : (
        open && (
          <CellPanel
            key={open.id}
            cell={open}
            file={t.rows.find((r) => r.documentId === open.documentId)?.name ?? ""}
            column={t.columns.find((c) => c.id === open.columnId)!}
            edit={edit}
            onSource={setSource}
            onChanged={settle}
            onClose={() => setOpenId(undefined)}
          />
        )
      )}
    </div>
  );
}

function CellButton({
  cell: c,
  kind,
  label,
  onOpen,
}: {
  cell: TableCell;
  kind: ColumnKind;
  label: string;
  onOpen: () => void;
}) {
  const words = c.edited ?? inWords(kind, c.answer);
  return (
    <button
      type="button"
      aria-label={`${label}: ${words || states[c.status].text}`}
      onClick={onOpen}
      className="block min-h-[52px] w-full cursor-pointer border-0 bg-transparent px-3 py-2 text-left text-ink hover:bg-side"
    >
      {words && <span className="line-clamp-3 whitespace-pre-line wrap-anywhere">{words}</span>}
      {c.confirmed ? (
        <span className="mt-0.5 block text-xs text-ok">{c.edited !== undefined ? "Corrected" : "Confirmed"}</span>
      ) : c.status === "check" || !words ? (
        <span className={words ? "mt-1 block" : ""}>
          {c.status === "not_found" || c.status === "queued" ? (
            <span className="text-soft">{states[c.status].text}</span>
          ) : (
            <Label look={states[c.status].look}>{states[c.status].text}</Label>
          )}
        </span>
      ) : null}
    </button>
  );
}

function CellPanel({
  cell,
  column,
  file,
  edit,
  onSource,
  onChanged,
  onClose,
}: {
  cell: TableCell;
  column: ReviewTable["columns"][number];
  file: string;
  edit: boolean;
  onSource: (s: Source) => void;
  onChanged: () => Promise<unknown>;
  onClose: () => void;
}) {
  const cache = useQueryClient();
  const params = { path: { cellId: cell.id } };
  const detail = useQuery<CellDetail>({
    queryKey: ["cell", cell.id, cell.status, cell.confirmed, cell.edited],
    queryFn: () => read(agents.GET("/v1/cells/{cellId}", { params })),
  });
  const [writing, setWriting] = useState<string>();
  const review = useMutation({
    mutationFn: (body: { action: "confirmed" | "corrected" | "reopened"; text?: string }) =>
      read(agents.PUT("/v1/cells/{cellId}", { params, body })),
    onSuccess: async () => {
      setWriting(undefined);
      await onChanged();
      await cache.invalidateQueries({ queryKey: ["cell", cell.id] });
    },
  });
  const busy = cell.status === "queued" || cell.status === "reading";
  const d = detail.data;
  const said: Record<CellDetail["edits"][number]["action"], string> = {
    confirmed: "Confirmed",
    corrected: "Corrected",
    reopened: "Opened again",
  };
  const line = (p: CellDetail["points"][number]): ReactNode => (
    <button
      type="button"
      onClick={() =>
        onSource({
          kind: "file",
          passageId: p.passageId,
          title: file,
          citations: [],
          decided: "",
          paragraph: 0,
          page: p.page,
        })
      }
      className="cursor-pointer border-0 bg-transparent p-0 text-left text-[13px] text-ink underline decoration-line underline-offset-2 hover:decoration-ink"
    >
      {file}, page {p.page}
    </button>
  );
  return (
    <Panel
      label="Cell"
      onClose={onClose}
      title={<h2 className="m-0 text-[15px] leading-snug font-semibold">{column.title}</h2>}
      top={
        <>
          <p className="my-1 text-[13px] text-soft">{column.question}</p>
          <p className="my-1 truncate text-[13px] text-soft">{file}</p>
        </>
      }
    >
      {cell.edited !== undefined ? (
        <>
          <p className="mt-3 mb-0 text-[15px] whitespace-pre-line">{cell.edited}</p>
          <p className="m-0 mt-1 text-[13px] text-soft">
            Written by a lawyer.{cell.answer && ` The AI had found: ${inWords(column.kind, cell.answer)}`}
          </p>
        </>
      ) : cell.answer ? (
        <p className="mt-3 mb-0 text-[15px] whitespace-pre-line">{inWords(column.kind, cell.answer)}</p>
      ) : (
        <p className="mt-3 mb-0">{states[cell.status].text}</p>
      )}
      {!cell.confirmed && cell.status === "check" && cell.answer && (
        <p className="mt-1 mb-0">
          <Label look="warn">Check this</Label>
        </p>
      )}
      {d?.note && <p className="mt-1 mb-0 text-[13px] text-warn">{d.note}</p>}
      {edit &&
        !busy &&
        (writing === undefined ? (
          <div className="mt-3 flex flex-wrap gap-2">
            {!cell.confirmed && cell.status !== "failed" && cell.status !== "stopped" && (
              <Button disabled={review.isPending} onClick={() => review.mutate({ action: "confirmed" })}>
                Confirm
              </Button>
            )}
            <Button quiet onClick={() => setWriting(cell.edited ?? inWords(column.kind, cell.answer))}>
              Correct
            </Button>
            {cell.confirmed && (
              <Button quiet disabled={review.isPending} onClick={() => review.mutate({ action: "reopened" })}>
                Undo
              </Button>
            )}
          </div>
        ) : (
          <form
            className="mt-3"
            onSubmit={(e) => {
              e.preventDefault();
              review.mutate({ action: "corrected", text: writing.trim() });
            }}
          >
            <textarea
              aria-label="The right answer"
              autoFocus
              rows={3}
              maxLength={2000}
              value={writing}
              onChange={(e) => setWriting(e.target.value)}
              className="block w-full rounded border border-line bg-page p-2 text-sm text-ink"
            />
            <div className="mt-2 flex gap-2">
              <Button type="submit" disabled={!writing.trim() || review.isPending}>
                Save
              </Button>
              <Button quiet onClick={() => setWriting(undefined)}>
                Cancel
              </Button>
            </div>
          </form>
        ))}
      {review.error && <Problem error={review.error} />}
      {detail.isPending && <Waiting>Opening the sources…</Waiting>}
      {detail.error && <Problem error={detail.error} retry={() => void detail.refetch()} />}
      {d && d.points.length > 0 && (
        <>
          <Eyebrow className="mt-6">Where it says so</Eyebrow>
          <ul className="m-0 mt-1 list-none p-0">
            {d.points.map((p, i) => (
              <li key={i} className="border-t border-line py-2">
                {d.points.length > 1 && <p className="m-0 font-medium">{inWords(column.kind, p.answer)}</p>}
                <p className="m-0 text-sm wrap-anywhere">“{p.quote}”</p>
                {line(p)}
              </li>
            ))}
          </ul>
        </>
      )}
      {d && d.removed > 0 && (
        <p className="mt-3 mb-0 text-[13px] text-soft">
          {count(d.removed, "answer")} left out: the quote or the source did not hold up.
        </p>
      )}
      {d && d.edits.length > 0 && (
        <>
          <Eyebrow className="mt-6">Decisions so far</Eyebrow>
          <ul className="m-0 mt-1 list-none p-0 text-[13px]">
            {d.edits.map((e) => (
              <li key={e.at} className="border-t border-line py-1.5">
                {said[e.action]}{" "}
                <span className="text-soft">
                  by {e.mine ? "you" : "a colleague"}, {day(e.at)}
                </span>
                {e.text && <span className="block">{e.text}</span>}
              </li>
            ))}
          </ul>
        </>
      )}
    </Panel>
  );
}

/** A table the agent suggests in a thread. Nothing is read until a lawyer makes it. */
export function ProposedTableCard({
  projectId,
  table,
  canEdit: edit,
}: {
  projectId: string;
  table: ProposedTable;
  canEdit: boolean;
}) {
  const cache = useQueryClient();
  const key = ["table", table.id];
  const made = useQuery<boolean>({
    queryKey: [...key, "made"],
    retry: false,
    queryFn: async () => {
      try {
        await read(agents.GET("/v1/tables/{tableId}", { params: { path: { tableId: table.id } } }));
        return true;
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return false;
        throw e;
      }
    },
  });
  const create = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/projects/{projectId}/tables", {
          params: { path: { projectId } },
          body: { id: table.id, title: table.title, columns: table.columns, documents: table.files.map((f) => f.id) },
        }),
      ),
    onSuccess: async () => {
      cache.setQueryData([...key, "made"], true);
      await cache.invalidateQueries({ queryKey: ["tables", projectId] });
    },
  });
  return (
    <section aria-label="Proposed table" className="my-3 rounded border border-line p-4">
      <Eyebrow>{made.data ? "Table" : "Proposed table"}</Eyebrow>
      <p className="mt-1 mb-0 font-medium">{table.title}</p>
      <ul className="m-0 mt-2 list-none p-0 text-[13px]">
        {table.columns.map((c, i) => (
          <li key={i} className="border-t border-line py-1.5">
            <span className="font-medium">{c.title}</span>{" "}
            <span className="text-soft">
              {c.question} · {kindNames[c.kind]}
            </span>
          </li>
        ))}
      </ul>
      <details className="border-t border-line py-1.5 text-[13px]">
        <summary className="cursor-pointer text-soft">{count(table.files.length, "file")}</summary>
        <ul className="m-0 mt-1 list-none p-0">
          {table.files.map((f) => (
            <li key={f.id} className="truncate">
              {f.name}
            </li>
          ))}
        </ul>
      </details>
      {create.error && <Problem error={create.error} />}
      <div className="mt-2 flex flex-wrap items-center gap-3 text-[13px]">
        {made.data ? (
          <Link
            to="/projects/$projectId/tables/$tableId"
            params={{ projectId, tableId: table.id }}
            className="font-medium text-ink"
          >
            Open the table
          </Link>
        ) : (
          edit &&
          made.data === false && (
            <>
              <Button disabled={create.isPending} onClick={() => create.mutate()}>
                Make this table
              </Button>
              <span className="text-soft">
                {readings(table.files.length, table.columns.length).text} Nothing is read until you agree.
              </span>
            </>
          )
        )}
      </div>
    </section>
  );
}
