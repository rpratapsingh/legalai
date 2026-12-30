import { core, type PreferenceList, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Page } from "./shell";
import { Button, ErrorNote, Waiting } from "./ui";

/** How this person likes answers written. It counts in all their threads and in nobody else's. */
export function Preferences() {
  const cache = useQueryClient();
  const list = useQuery<PreferenceList>({
    queryKey: ["preferences"],
    queryFn: () => read(core.GET("/v1/preferences")),
  });
  const [words, setWords] = useState("");
  const id = useRef(crypto.randomUUID()); // the same one, however often it is sent
  const settle = () => cache.invalidateQueries({ queryKey: ["preferences"] });
  const add = useMutation({
    mutationFn: () => read(core.POST("/v1/preferences", { body: { id: id.current, text: words.trim() } })),
    onSuccess: () => {
      setWords("");
      id.current = crypto.randomUUID();
      return settle();
    },
  });
  const remove = useMutation({
    mutationFn: (preferenceId: string) =>
      read(core.DELETE("/v1/preferences/{preferenceId}", { params: { path: { preferenceId } } })),
    onSuccess: settle,
  });
  const all = list.data?.preferences ?? [];
  return (
    <Page>
      <h1 className="m-0 text-xl font-semibold">My preferences</h1>
      <p className="m-0 mt-1 mb-5 text-sm text-soft">
        How you like answers written. They count in all your threads. Nobody else sees them, and they never change the
        checks on sources.
      </p>
      {list.isPending && <Waiting>Loading your preferences…</Waiting>}
      {(list.error ?? add.error ?? remove.error) && <ErrorNote error={list.error ?? add.error ?? remove.error} />}
      {list.isSuccess && all.length === 0 && <p className="text-soft">You have none yet.</p>}
      <ul className="m-0 list-none p-0">
        {all.map((p) => (
          <li key={p.id} className="flex items-start justify-between gap-3 border-t border-line py-2.5">
            <span className="min-w-0 wrap-anywhere">{p.text}</span>
            <Button quiet disabled={remove.isPending} onClick={() => remove.mutate(p.id)}>
              Delete
            </Button>
          </li>
        ))}
      </ul>
      {list.data && all.length >= list.data.most ? (
        <p className="text-[13px] text-warn">You can keep {list.data.most}. Delete one to add another.</p>
      ) : (
        list.isSuccess && (
          <form
            className="mt-4 flex items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              add.mutate();
            }}
          >
            <label className="block flex-1 text-[13px] text-soft">
              New preference
              <input
                value={words}
                maxLength={200}
                onChange={(e) => setWords(e.target.value)}
                placeholder="For example: Begin with the conclusion"
                className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
              />
            </label>
            <Button type="submit" disabled={!words.trim() || add.isPending}>
              Add
            </Button>
          </form>
        )
      )}
    </Page>
  );
}
