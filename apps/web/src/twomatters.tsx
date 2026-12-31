import { core, type Matter, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { canEdit, useMatters, useMe } from "./data";
import { Button, ErrorNote, Eyebrow } from "./ui";

/** The name of a matter this person can open. */
export function MatterName({ id }: { id: string }) {
  return <>{useMatters().data?.find((m) => m.id === id)?.name ?? "another matter"}</>;
}

const field = "min-w-0 max-w-full truncate rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink";

/** A list of the other matters this person can open, a closed one too, because it is only read. */
function OtherMatters({
  than,
  label,
  value,
  onPick,
}: {
  than: string;
  label: string;
  value: string;
  onPick: (id: string) => void;
}) {
  const matters = useMatters();
  const others = (matters.data ?? []).filter((m) => m.id !== than);
  return (
    <select aria-label={label} value={value} onChange={(e) => onPick(e.target.value)} className={field}>
      <option value="">{matters.data && others.length === 0 ? "You can open no other matter" : `${label}…`}</option>
      {others.map((m) => (
        <option key={m.id} value={m.id}>
          {m.clientName} / {m.name}
        </option>
      ))}
    </select>
  );
}

/** Offers a second matter for a question. Shows nothing while the firm does not allow it. */
export function AddMatter({ matterId, onPick }: { matterId: string; onPick: (id: string) => void }) {
  if (!useMe().data?.twoMatters) return null;
  return <OtherMatters than={matterId} label="Add a matter" value="" onPick={(id) => id && onPick(id)} />;
}

/** What adding a matter does, before the question is sent. */
export function BeforeAdding({ matter, second, threadId }: { matter: Matter; second: string; threadId?: string }) {
  const other = useMatters().data?.find((m) => m.id === second);
  return (
    <div role="note" className="mt-2 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
      {other && other.clientId !== matter.clientId && (
        <p className="m-0 mb-1 font-medium">
          {other.name} belongs to another client, {other.clientName}. Check that you may use the papers of both clients
          together.
        </p>
      )}
      <p className="m-0">
        {threadId
          ? "From now on only people who can open both matters see this thread, with everything already in it. This can't be undone."
          : "Only people who can open both matters will see this thread."}
      </p>
    </div>
  );
}

/** Starts a thread that reads this matter and another one. */
export function CompareMatters({ matter }: { matter: Matter }) {
  const me = useMe();
  const go = useNavigate();
  const [other, setOther] = useState("");
  if (!me.data?.twoMatters || !canEdit(matter)) return null;
  return (
    <section>
      <Eyebrow as="h2">Compare with another matter</Eyebrow>
      <p className="m-0 mt-2 text-[13px] text-soft">
        One thread reads the files and case facts of both. Only people who can open both matters see it.
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-2">
        <OtherMatters than={matter.id} label="Choose a matter" value={other} onPick={setOther} />
        <Button disabled={!other} onClick={() => void go({ to: "/new", search: { matter: matter.id, with: other } })}>
          Compare
        </Button>
      </div>
    </section>
  );
}

/** The firm's switch, for admins. */
export function TwoMattersSwitch() {
  const cache = useQueryClient();
  const on = useQuery({ queryKey: ["two-matters"], queryFn: () => read(core.GET("/v1/two-matters")) });
  const save = useMutation({
    mutationFn: (v: boolean) => read(core.PUT("/v1/two-matters", { body: { on: v } })),
    onSuccess: () => Promise.all(["two-matters", "me"].map((k) => cache.invalidateQueries({ queryKey: [k] }))),
  });
  if (!on.data) return on.error ? <ErrorNote error={on.error} /> : null;
  return (
    <div className="mb-6 rounded border border-line p-4">
      <label className="flex cursor-pointer items-start gap-3">
        <input
          type="checkbox"
          className="mt-1"
          checked={on.data.on}
          disabled={save.isPending}
          onChange={(e) => save.mutate(e.target.checked)}
        />
        <span>
          <span className="block font-medium">Let a thread read a second matter</span>
          <span className="block text-[13px] text-soft">
            A lawyer can then add another matter they can open to a thread, also one of another client, after a warning.
            Only people who can open both see that thread, and walls still apply. Turned off again, those threads can
            still be read, but nothing new can be asked in them.
          </span>
        </span>
      </label>
      {save.error && <ErrorNote error={save.error} />}
    </div>
  );
}
