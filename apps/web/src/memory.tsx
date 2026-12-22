import { agents, type Note, type NoteList, type Project, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { canEdit } from "./data";
import { day } from "./format";
import { Button, Eyebrow, Problem, Waiting } from "./ui";

/** Short notes the agent keeps in mind for this matter, and for no other. */
export function Memory({ project }: { project: Project }) {
  const cache = useQueryClient();
  const key = ["notes", project.id],
    path = { projectId: project.id },
    edit = canEdit(project);
  const notes = useQuery<NoteList>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/projects/{projectId}/notes", { params: { path } })),
  });
  const [words, setWords] = useState("");
  const id = useRef(crypto.randomUUID()); // the same note, however often it is sent
  const settle = () => cache.invalidateQueries({ queryKey: key });
  const add = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/projects/{projectId}/notes", {
          params: { path },
          body: { id: id.current, text: words.trim() },
        }),
      ),
    onSuccess: () => {
      setWords("");
      id.current = crypto.randomUUID();
      return settle();
    },
  });
  const saved = notes.data?.notes.filter((n) => n.state === "saved") ?? [],
    proposed = notes.data?.notes.filter((n) => n.state === "proposed") ?? [];
  const full = !!notes.data && saved.length >= notes.data.most;
  return (
    <>
      <h2 className="m-0 text-base font-semibold">Memory</h2>
      <p className="m-0 mt-1 mb-5 text-sm text-soft">
        Short notes the agent keeps in mind when it works through a request in this matter. They guide it and are never
        used as a source. Quick answers do not use them, and no other matter sees them.
      </p>
      {notes.isPending && <Waiting>Loading notes…</Waiting>}
      {notes.error && <Problem error={notes.error} retry={() => void notes.refetch()} />}
      {proposed.length > 0 && (
        <section className="mb-6">
          <Eyebrow>Proposed by the agent</Eyebrow>
          <p className="m-0 mt-1 text-[13px] text-soft">Not used until someone saves them.</p>
          <ul className="m-0 mt-2 list-none p-0">
            {proposed.map((n) => (
              <Line key={n.id} note={n} edit={edit} onDone={settle} />
            ))}
          </ul>
        </section>
      )}
      {edit &&
        notes.isSuccess &&
        (full ? (
          <p className="text-[13px] text-warn">
            This matter keeps {saved.length} notes, which is the most it can. Delete one to add another.
          </p>
        ) : (
          <form
            className="mb-4 flex items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              add.mutate();
            }}
          >
            <label className="block flex-1 text-[13px] text-soft">
              New note
              <input
                value={words}
                maxLength={500}
                onChange={(e) => setWords(e.target.value)}
                placeholder="For example: We act for the buyer"
                className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
              />
            </label>
            <Button type="submit" disabled={!words.trim() || add.isPending}>
              Add
            </Button>
          </form>
        ))}
      {add.error && <Problem error={add.error} />}
      {notes.isSuccess && saved.length === 0 && <p className="text-soft">Nothing is remembered yet.</p>}
      <ul className="m-0 list-none p-0">
        {saved.map((n) => (
          <Line key={n.id} note={n} edit={edit} onDone={settle} />
        ))}
      </ul>
    </>
  );
}

function Line({ note: n, edit, onDone }: { note: Note; edit: boolean; onDone: () => Promise<unknown> }) {
  const [words, setWords] = useState<string>();
  const params = { path: { noteId: n.id } };
  const save = useMutation({
    mutationFn: (text: string) => read(agents.PUT("/v1/notes/{noteId}", { params, body: { text } })),
    onSuccess: async () => {
      await onDone();
      setWords(undefined);
    },
  });
  const remove = useMutation({
    mutationFn: () => read(agents.DELETE("/v1/notes/{noteId}", { params })),
    onSuccess: onDone,
  });
  const busy = save.isPending || remove.isPending,
    proposed = n.state === "proposed";
  return (
    <li className="border-t border-line py-2.5">
      {words !== undefined ? (
        <form
          className="flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate(words.trim());
          }}
        >
          <input
            aria-label="Note"
            autoFocus
            maxLength={500}
            value={words}
            onChange={(e) => setWords(e.target.value)}
            className="min-w-[200px] flex-1 rounded border border-line bg-page px-3 py-1.5 text-sm text-ink"
          />
          <Button type="submit" disabled={!words.trim() || busy}>
            Save
          </Button>
          <Button quiet onClick={() => setWords(undefined)}>
            Cancel
          </Button>
        </form>
      ) : (
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <p className="m-0 wrap-anywhere">{n.text}</p>
            <p className="m-0 text-xs text-soft">
              {n.fromAgent ? "Suggested by the agent" : "Written by a person"}
              {!proposed && `, saved by ${n.mine ? "you" : "a colleague"} on ${day(n.changedAt)}`}
            </p>
          </div>
          {edit && (
            <div className="flex gap-2">
              {proposed && (
                <Button disabled={busy} onClick={() => save.mutate(n.text)}>
                  Save
                </Button>
              )}
              <Button quiet disabled={busy} onClick={() => setWords(n.text)}>
                Edit
              </Button>
              <Button quiet disabled={busy} onClick={() => remove.mutate()}>
                {proposed ? "Dismiss" : "Delete"}
              </Button>
            </div>
          )}
        </div>
      )}
      {(save.error ?? remove.error) && <Problem error={save.error ?? remove.error} />}
    </li>
  );
}
