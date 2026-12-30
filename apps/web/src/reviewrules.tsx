import { core, read, type ReviewRuleList } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Button, ErrorNote, Waiting } from "./ui";

const ideas = [
  "Evidence before conclusions",
  "Say which facts are disputed",
  "Name the forum and the limitation period",
];
const input = "block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink";

/** The firm's own rules for every answer. They add to the safety rules and cannot loosen them. */
export function ReviewRules() {
  const cache = useQueryClient();
  const list = useQuery<ReviewRuleList>({
    queryKey: ["review-rules"],
    queryFn: () => read(core.GET("/v1/review-rules")),
  });
  const [words, setWords] = useState("");
  const [changing, setChanging] = useState<{ id: string; text: string }>();
  const id = useRef(crypto.randomUUID()); // the same one, however often it is sent
  const settle = () => cache.invalidateQueries({ queryKey: ["review-rules"] });
  const add = useMutation({
    mutationFn: () => read(core.POST("/v1/review-rules", { body: { id: id.current, text: words.trim() } })),
    onSuccess: () => {
      setWords("");
      id.current = crypto.randomUUID();
      return settle();
    },
  });
  const change = useMutation({
    mutationFn: ({ id: ruleId, text }: { id: string; text: string }) =>
      read(core.PUT("/v1/review-rules/{ruleId}", { params: { path: { ruleId } }, body: { text: text.trim() } })),
    onSuccess: () => {
      setChanging(undefined);
      return settle();
    },
  });
  const remove = useMutation({
    mutationFn: (ruleId: string) => read(core.DELETE("/v1/review-rules/{ruleId}", { params: { path: { ruleId } } })),
    onSuccess: settle,
  });
  const all = list.data?.rules ?? [];
  const error = list.error ?? add.error ?? change.error ?? remove.error;
  const left = ideas.filter((i) => !all.some((r) => r.text === i));
  return (
    <>
      <p className="mt-0 mb-4 max-w-prose text-[13px] text-soft">
        Rules for every answer in the firm. Each plan shows them, and the second reader marks a point that breaks one.
        legalAI's own safety rules always apply and can't be changed here: every point needs a source, a matter stays
        apart from others, and nothing is sent.
      </p>
      {list.isPending && <Waiting>Loading the rules…</Waiting>}
      {error && <ErrorNote error={error} />}
      {list.isSuccess && all.length === 0 && <p className="text-soft">Your firm has none yet.</p>}
      <ul className="m-0 list-none p-0">
        {all.map((r) => (
          <li key={r.id} className="border-t border-line py-2.5">
            {changing?.id === r.id ? (
              <form
                className="flex items-end gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  change.mutate(changing);
                }}
              >
                <input
                  aria-label="Rule"
                  maxLength={200}
                  value={changing.text}
                  onChange={(e) => setChanging({ id: r.id, text: e.target.value })}
                  className={input}
                />
                <Button type="submit" disabled={!changing.text.trim() || change.isPending}>
                  Save
                </Button>
                <Button quiet onClick={() => setChanging(undefined)}>
                  Cancel
                </Button>
              </form>
            ) : (
              <div className="flex items-start justify-between gap-3">
                <span className="min-w-0 wrap-anywhere">{r.text}</span>
                <span className="flex shrink-0 gap-2">
                  <Button quiet aria-label={`Edit: ${r.text}`} onClick={() => setChanging({ id: r.id, text: r.text })}>
                    Edit
                  </Button>
                  <Button
                    quiet
                    aria-label={`Remove: ${r.text}`}
                    disabled={remove.isPending}
                    onClick={() => remove.mutate(r.id)}
                  >
                    Remove
                  </Button>
                </span>
              </div>
            )}
          </li>
        ))}
      </ul>
      {list.data && all.length >= list.data.most ? (
        <p className="text-[13px] text-warn">A firm can keep {list.data.most}. Remove one to add another.</p>
      ) : (
        list.isSuccess && (
          <form
            className="mt-4"
            onSubmit={(e) => {
              e.preventDefault();
              add.mutate();
            }}
          >
            <div className="flex items-end gap-2">
              <label className="block flex-1 text-[13px] text-soft">
                New rule
                <input
                  value={words}
                  maxLength={200}
                  onChange={(e) => setWords(e.target.value)}
                  className={`mt-1 ${input}`}
                />
              </label>
              <Button type="submit" disabled={!words.trim() || add.isPending}>
                Add
              </Button>
            </div>
            {left.length > 0 && (
              <p className="mt-2 mb-0 flex flex-wrap items-center gap-2 text-[13px] text-soft">
                For example:
                {left.map((i) => (
                  <Button key={i} quiet onClick={() => setWords(i)}>
                    {i}
                  </Button>
                ))}
              </p>
            )}
          </form>
        )
      )}
    </>
  );
}
