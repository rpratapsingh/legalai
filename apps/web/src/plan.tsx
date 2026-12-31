import { agents, type PlanDecision, type ProposedPlan, read, type SecondReading } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { type Choices, fits, PlannedSearches } from "./outside";
import { count } from "./sources";
import { Button, Check, Eyebrow, ErrorNote, TriangleAlert } from "./ui";

const decided = { approve: "Approved", change: "Changed", reject: "Rejected" };

/** The plan of a piece of work. The steps and assumptions are the model's words; each
 *  check was made by our code. Nothing starts before it is approved. */
export function PlanCard({
  taskId,
  plan,
  canEdit,
  open,
}: {
  taskId: string;
  plan: ProposedPlan & { decision?: PlanDecision };
  canEdit: boolean;
  /** Whether this plan is the one that waits. */
  open: boolean;
}) {
  const queries = useQueryClient();
  const [changes, setChanges] = useState<string>();
  const searches = plan.searches ?? [];
  const [chosen, setChosen] = useState<Choices>({});
  const send = searches.flatMap((s) => {
    const c = chosen[s.id];
    return c?.send ? [{ id: s.id, words: c.words.trim() }] : [];
  });
  const decide = useMutation({
    mutationFn: (d: PlanDecision) =>
      read(agents.POST("/v1/tasks/{taskId}/plan", { params: { path: { taskId } }, body: { planId: plan.id, ...d } })),
    onSuccess: () => queries.invalidateQueries({ queryKey: ["waiting"] }),
  });
  const busy = decide.isPending || decide.isSuccess;
  const body = (
    <>
      <ol className="m-0 list-decimal pl-5">
        {plan.steps.map((s) => (
          <li key={s} className="py-0.5">
            {s}
          </li>
        ))}
      </ol>
      {plan.assumptions.length > 0 && (
        <>
          <Eyebrow as="h4" className="mt-3 mb-1">
            It assumes
          </Eyebrow>
          <ul className="m-0 list-disc pl-5">
            {plan.assumptions.map((s) => (
              <li key={s} className="py-0.5">
                {s}
              </li>
            ))}
          </ul>
        </>
      )}
      <Eyebrow as="h4" className="mt-3 mb-1">
        Checked by our code
      </Eyebrow>
      <ul className="m-0 grid list-none gap-1 p-0">
        {plan.checks.map((c) => (
          <li key={c.text} className="flex gap-2">
            <span className="mt-[3px] shrink-0">
              {c.ok ? (
                <Check size={14} className="text-ok" aria-label="Passed" />
              ) : (
                <TriangleAlert size={14} className="text-warn" aria-label="Failed" />
              )}
            </span>
            <span className={c.ok ? "" : "font-medium text-warn"}>{c.text}</span>
          </li>
        ))}
      </ul>
      {plan.rules.length > 0 && (
        <>
          <Eyebrow as="h4" className="mt-3 mb-1">
            Your firm's review rules
          </Eyebrow>
          <ul className="m-0 list-disc pl-5">
            {plan.rules.map((r) => (
              <li key={r} className="py-0.5">
                {r}
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
  if (plan.decision || !open)
    return (
      <details className="mb-2 text-[13px]">
        <summary className="cursor-pointer text-soft">
          The plan{plan.decision ? ` · ${decided[plan.decision.how]}` : ""}
        </summary>
        <div className="mt-2 rounded border border-line p-3">
          {body}
          {plan.decision?.text && <p className="mt-3 mb-0 whitespace-pre-wrap">You asked: {plan.decision.text}</p>}
          {plan.decision?.how === "approve" && searches.length > 0 && !plan.decision.searches?.length && (
            <p className="mt-3 mb-0">None of the proposed searches was sent outside the firm.</p>
          )}
        </div>
      </details>
    );
  return (
    <section aria-label="Proposed plan" className="mb-3 rounded border border-line p-4 text-[13px]">
      <h3 className="mt-0 mb-2 text-sm font-semibold">The plan. Nothing has started yet.</h3>
      {body}
      {searches.length > 0 && (
        <PlannedSearches searches={searches} chosen={chosen} onChange={setChosen} disabled={!canEdit || busy} />
      )}
      {decide.error && <ErrorNote error={decide.error} />}
      {canEdit &&
        (changes === undefined ? (
          <div className="mt-4 flex flex-wrap gap-2">
            <Button
              disabled={busy || plan.checks.some((c) => !c.ok) || send.some((s) => !fits(s.words))}
              onClick={() => decide.mutate({ how: "approve", ...(send.length > 0 && { searches: send }) })}
            >
              {send.length > 0
                ? `Approve and send ${send.length === 1 ? "the search" : `${send.length} searches`}`
                : "Approve and start"}
            </Button>
            {plan.canChange && (
              <Button quiet disabled={busy} onClick={() => setChanges("")}>
                Change
              </Button>
            )}
            <Button quiet disabled={busy} onClick={() => decide.mutate({ how: "reject" })}>
              Reject
            </Button>
          </div>
        ) : (
          <form
            className="mt-4"
            onSubmit={(e) => {
              e.preventDefault();
              decide.mutate({ how: "change", text: changes.trim() });
            }}
          >
            <label className="block text-soft">
              What should change?
              <textarea
                rows={2}
                maxLength={1000}
                value={changes}
                onChange={(e) => setChanges(e.target.value)}
                className="mt-1 mb-2 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
              />
            </label>
            <Button type="submit" disabled={busy || !changes.trim()}>
              Ask for a new plan
            </Button>{" "}
            <Button quiet disabled={busy} onClick={() => setChanges(undefined)}>
              Cancel
            </Button>
          </form>
        ))}
    </section>
  );
}

/** What the second reader did with the whole answer. */
export function SecondReader({ of }: { of?: SecondReading }) {
  if (of?.state === "failed")
    return (
      <p className="mb-3 text-[13px] text-warn">
        The second reader could not finish. Each point passed its own checks, but nobody read the answer as a whole.
      </p>
    );
  if (of?.state !== "done") return null;
  const did = [of.repaired > 0 && `repaired ${of.repaired}`, of.removed > 0 && `removed ${of.removed}`].filter(Boolean);
  return (
    <p className="mb-3 text-[13px] text-soft">
      A second reader, another model, checked {count(of.checked, "point")} against the papers
      {did.length > 0 ? ` and ${did.join(" and ")}` : " and changed nothing"}.
    </p>
  );
}
