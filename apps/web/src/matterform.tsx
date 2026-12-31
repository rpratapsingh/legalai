import { agents, type Client, core, type Kind, type Matter, read } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { canEdit, useClients } from "./data";
import { kinds } from "./format";
import { CourtLookup, partiesOf, useCourts } from "./outside";
import { Button, Eyebrow, Field, ErrorNote } from "./ui";

/** The words of a new matter's form, as the lawyer sees them. */
export type Form = {
  client: string;
  name: string;
  kind: Kind;
  opposing: string;
  court: string;
  number: string;
  goal: string;
  areas: string;
  matterNumber: string;
  side: string;
  about: string;
};

export const blank: Form = {
  client: "",
  name: "",
  kind: "litigation",
  opposing: "",
  court: "",
  number: "",
  goal: "",
  areas: "",
  matterNumber: "",
  side: "",
  about: "",
};

const areasOf = (s: string) =>
  s
    .split(",")
    .map((a) => a.trim())
    .filter(Boolean)
    .slice(0, 10);

/** The client a typed name means: the same name, one that starts the same way, or none. */
export function clientFor(typed: string, clients: Client[]): { exact?: Client; maybe?: Client } {
  const t = typed.trim().toLowerCase();
  if (!t) return {};
  const exact = clients.find((c) => c.name.toLowerCase() === t);
  if (exact) return { exact };
  const maybe = clients.find(
    (c) => c.name.toLowerCase().startsWith(t) || (t.length >= 4 && c.name.toLowerCase().includes(t)),
  );
  return { maybe };
}

/** Makes the matter, and the client first when it is new. */
export async function make(f: Form, client: string | undefined) {
  const clientId = client ?? (await read(core.POST("/v1/clients", { body: { name: f.client.trim() } }))).id;
  const made = await read(
    core.POST("/v1/matters", {
      body: {
        clientId,
        kind: f.kind,
        name: f.name.trim(),
        opposingParty: f.opposing,
        court: f.court,
        caseNumber: f.number,
        clientGoal: f.goal,
        practiceAreas: areasOf(f.areas),
        matterNumber: f.matterNumber,
        ourSide: f.side,
        description: f.about,
      },
    }),
  );
  return { ...made, clientId };
}

/** A new matter. With a client given, it is for that client; otherwise the lawyer names one. */
export function NewMatter({ client, onCancel }: { client?: Client; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const clients = useClients();
  const [f, setF] = useState<Form>({ ...blank, client: client?.name ?? "" });
  const [more, setMore] = useState(false);
  const [describe, setDescribe] = useState(false);
  const [lookUp, setLookUp] = useState(false);
  const courts = useCourts();
  const [words, setWords] = useState("");
  const [made, setMade] = useState<string>();
  const set = (k: keyof Form) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const found = client ? { exact: client } : clientFor(f.client, clients.data ?? []);
  const open = (matterId: string) => go({ to: "/matters/$matterId", params: { matterId } });
  const fill = useMutation({
    mutationFn: () => read(agents.POST("/v1/matter-form", { body: { description: words } })),
    onSuccess: (p) => {
      setF({
        client: client?.name ?? (p.clientName || f.client),
        name: p.name || f.name,
        kind: p.kind,
        opposing: p.opposingParty,
        court: p.court,
        number: p.caseNumber,
        goal: p.clientGoal,
        areas: p.practiceAreas.join(", "),
        matterNumber: f.matterNumber,
        side: p.ourSide,
        about: p.description,
      });
      setMore(true);
      setDescribe(false);
    },
  });
  const create = useMutation({
    mutationFn: () => make(f, found.exact?.id),
    onSuccess: async (r) => {
      await Promise.all([
        cache.invalidateQueries({ queryKey: ["matters"] }),
        cache.invalidateQueries({ queryKey: ["clients"] }),
      ]);
      if (r.possibleConflict) setMade(r.id);
      else await open(r.id);
    },
  });
  if (made)
    return (
      <div role="alert" className="mb-6 rounded bg-warn-bg p-4 text-warn">
        <p className="m-0 font-medium">Possible conflict with an existing client</p>
        <p className="my-2 text-[13px]">
          The matter was created and this was recorded. Ask your conflicts team before you add files.
        </p>
        <Button quiet onClick={() => void open(made)}>
          Open matter
        </Button>
      </div>
    );
  return (
    <form
      onSubmit={(e: FormEvent<HTMLFormElement>) => {
        e.preventDefault();
        if (!create.isPending && f.name.trim() && f.client.trim()) create.mutate();
      }}
      className="mb-6 grid grid-cols-2 gap-4 rounded border border-line p-4"
    >
      <div className="col-span-2">
        {describe ? (
          <div className="grid gap-2">
            <label className="block text-[13px]">
              <span className="text-soft">Describe the matter in your own words</span>
              <textarea
                value={words}
                onChange={(e) => setWords(e.target.value)}
                maxLength={4000}
                rows={4}
                className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
              />
            </label>
            <p className="m-0 text-[13px] text-soft">
              legalAI fills in the form from what you write. Names, courts and numbers are kept only as you wrote them.
              Check the form before you create the matter.
            </p>
            {fill.error && <ErrorNote error={fill.error} />}
            <div className="flex gap-2">
              <Button disabled={!words.trim() || fill.isPending} onClick={() => fill.mutate()}>
                {fill.isPending ? "Filling in…" : "Fill in the form"}
              </Button>
              <Button quiet onClick={() => setDescribe(false)}>
                Back to the form
              </Button>
            </div>
          </div>
        ) : lookUp ? (
          <CourtLookup
            onCancel={() => setLookUp(false)}
            onUse={(r, side) => {
              const ours = partiesOf(r, side),
                other = partiesOf(r, side === "petitioner" ? "respondent" : "petitioner");
              setF({
                ...f,
                client: client?.name ?? (ours[0] || f.client).slice(0, 200),
                name: r.title.slice(0, 200) || f.name,
                kind: "litigation",
                opposing: other.join(", ").slice(0, 200),
                court: r.court.slice(0, 200),
                number: r.caseNumber.slice(0, 100),
                side,
                about: [
                  f.about.trim(),
                  r.filedOn && `Filed on ${r.filedOn}.`,
                  r.nextHearing && `Next hearing on ${r.nextHearing}.`,
                ]
                  .filter(Boolean)
                  .join(" ")
                  .slice(0, 2000),
              });
              setMore(true);
              setLookUp(false);
            }}
          />
        ) : (
          <div className="flex flex-wrap gap-4">
            {[
              { name: "Start from a description", go: setDescribe, shown: true },
              { name: "Start from a court record", go: setLookUp, shown: courts.length > 0 },
            ].map(
              (w) =>
                w.shown && (
                  <button
                    key={w.name}
                    type="button"
                    onClick={() => w.go(true)}
                    className="cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft underline underline-offset-2 hover:text-ink"
                  >
                    {w.name}
                  </button>
                ),
            )}
          </div>
        )}
      </div>
      {!client && (
        <div className="col-span-2">
          <Field
            label="Client"
            required
            maxLength={200}
            value={f.client}
            onChange={set("client")}
            list="clients"
            autoComplete="off"
          />
          <datalist id="clients">
            {(clients.data ?? []).map((c) => (
              <option key={c.id} value={c.name} />
            ))}
          </datalist>
          {f.client.trim() && !found.exact && (
            <p className="m-0 mt-1 text-[13px] text-soft">
              {found.maybe ? (
                <>
                  Do you mean{" "}
                  <button
                    type="button"
                    onClick={() => setF({ ...f, client: found.maybe?.name ?? f.client })}
                    className="cursor-pointer border-0 bg-transparent p-0 font-medium text-ink underline underline-offset-2"
                  >
                    {found.maybe.name}
                  </button>
                  ? Otherwise a new client is made.
                </>
              ) : (
                <>A new client, “{f.client.trim()}”, is made with the matter.</>
              )}
            </p>
          )}
        </div>
      )}
      <fieldset className="col-span-2 m-0 border-0 p-0">
        <legend className="mb-1 p-0 text-[13px] text-soft">Type</legend>
        <div className="flex flex-wrap gap-2">
          {(Object.keys(kinds) as Kind[]).map((k) => (
            <label
              key={k}
              className={`cursor-pointer rounded border px-3 py-1.5 text-[13px] has-focus-visible:outline-2 ${k === f.kind ? "border-act font-medium" : "border-line text-soft"}`}
            >
              <input
                type="radio"
                name="kind"
                className="sr-only"
                checked={k === f.kind}
                onChange={() => setF({ ...f, kind: k })}
              />
              {kinds[k]}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="col-span-2">
        <Field
          label="Matter name"
          required
          maxLength={200}
          autoFocus={!!client}
          value={f.name}
          onChange={set("name")}
        />
      </div>
      <Field label="Opposing party (optional)" maxLength={200} value={f.opposing} onChange={set("opposing")} />
      <Field label="Court (optional)" maxLength={200} value={f.court} onChange={set("court")} />
      <Field label="Case number (optional)" maxLength={100} value={f.number} onChange={set("number")} />
      <div className="col-span-2">
        <button
          type="button"
          aria-expanded={more}
          onClick={() => setMore(!more)}
          className="cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft underline underline-offset-2 hover:text-ink"
        >
          {more ? "Fewer details" : "More details"}
        </button>
      </div>
      {more && <Details f={f} set={set} />}
      <p className="col-span-2 m-0 text-[13px] text-soft">Only you can see the matter until people are added to it.</p>
      {create.error && (
        <div className="col-span-2">
          <ErrorNote error={create.error} />
        </div>
      )}
      <div className="col-span-2 flex justify-end gap-2">
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" disabled={create.isPending || !f.name.trim() || !f.client.trim()}>
          Create matter
        </Button>
      </div>
    </form>
  );
}

function Details({ f, set }: { f: Form; set: (k: keyof Form) => (e: { target: { value: string } }) => void }) {
  return (
    <>
      <div className="col-span-2">
        <Field label="What the client wants" maxLength={1000} value={f.goal} onChange={set("goal")} />
      </div>
      <Field label="Practice areas, with commas between" maxLength={600} value={f.areas} onChange={set("areas")} />
      <Field label="The side we act for" maxLength={100} value={f.side} onChange={set("side")} />
      <Field label="Our matter number" maxLength={100} value={f.matterNumber} onChange={set("matterNumber")} />
      <label className="col-span-2 block text-[13px]">
        <span className="text-soft">Description</span>
        <textarea
          value={f.about}
          onChange={set("about")}
          maxLength={2000}
          rows={3}
          className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
        />
      </label>
    </>
  );
}

/** One row of a pasted list: client, matter name, and optionally its type and number. */
export type Row = { client: string; name: string; kind: Kind; number: string; problem: string };

const kindOf = (s: string): Kind | undefined => {
  const t = s.trim().toLowerCase().replace(/\s+/g, "_");
  if (!t) return "litigation";
  if (t in kinds) return t as Kind;
  return (Object.keys(kinds) as Kind[]).find((k) => kinds[k].toLowerCase() === s.trim().toLowerCase());
};

/** Reads a list pasted from a spreadsheet or typed with | between the parts. */
export function rows(text: string): Row[] {
  return text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
    .slice(0, 100)
    .map((l) => {
      const [client = "", name = "", kind = "", number = ""] = (l.includes("\t") ? l.split("\t") : l.split("|")).map(
        (p) => p.trim(),
      );
      const k = kindOf(kind);
      const problem =
        !client || !name
          ? "Give a client and a matter name."
          : !k
            ? `“${kind}” is not a type of matter.`
            : client.length > 200 || name.length > 200
              ? "Too long."
              : "";
      return { client, name, kind: k ?? "litigation", number, problem };
    });
}

/** Several matters at once, from a list. Each is checked before anything is made. */
export function SeveralMatters({ onCancel }: { onCancel: () => void }) {
  const cache = useQueryClient();
  const clients = useClients();
  const [text, setText] = useState("");
  const [results, setResults] = useState<{ row: Row; id?: string; error?: string }[]>();
  const list = rows(text);
  const fine = list.length > 0 && list.every((r) => !r.problem);
  const create = useMutation({
    mutationFn: async () => {
      const out: { row: Row; id?: string; error?: string }[] = [];
      const known = new Map((clients.data ?? []).map((c) => [c.name.toLowerCase(), c.id]));
      for (const row of list) {
        try {
          const made = await make(
            { ...blank, client: row.client, name: row.name, kind: row.kind, matterNumber: row.number },
            known.get(row.client.toLowerCase()),
          );
          known.set(row.client.toLowerCase(), made.clientId);
          out.push({ row, id: made.id });
        } catch (e) {
          out.push({ row, error: e instanceof Error ? e.message : "It was not made." });
        }
      }
      return out;
    },
    onSuccess: async (out) => {
      setResults(out);
      await Promise.all([
        cache.invalidateQueries({ queryKey: ["matters"] }),
        cache.invalidateQueries({ queryKey: ["clients"] }),
      ]);
    },
  });
  if (results)
    return (
      <div className="mb-6 rounded border border-line p-4">
        <p className="m-0 mb-2 font-medium">
          {results.filter((r) => r.id).length} of {results.length} matters were made.
        </p>
        <ul className="m-0 list-none p-0 text-[13px]">
          {results.map((r, i) => (
            <li key={i} className="border-t border-line py-1.5">
              {r.id ? (
                <Link to="/matters/$matterId" params={{ matterId: r.id }}>
                  {r.row.client}: {r.row.name}
                </Link>
              ) : (
                <span className="text-gap">
                  {r.row.client}: {r.row.name}. {r.error}
                </span>
              )}
            </li>
          ))}
        </ul>
        <Button quiet className="mt-3" onClick={onCancel}>
          Done
        </Button>
      </div>
    );
  return (
    <div className="mb-6 grid gap-3 rounded border border-line p-4">
      <label className="block text-[13px]">
        <span className="text-soft">
          One matter on each line: client, matter name, and if you like its type and your matter number. Paste from a
          spreadsheet, or put | between the parts.
        </span>
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={6}
          className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 font-mono text-[13px] text-ink"
          placeholder={"Example Pumps | Recovery from Sample Mills | Litigation | EP/2025/7"}
        />
      </label>
      {list.length > 0 && (
        <table className="w-full border-collapse text-left text-[13px]">
          <thead>
            <tr className="text-soft">
              <th className="py-1 font-normal">Client</th>
              <th className="py-1 font-normal">Matter</th>
              <th className="py-1 font-normal">Type</th>
              <th className="py-1 font-normal">Number</th>
            </tr>
          </thead>
          <tbody>
            {list.map((r, i) => {
              const c = clientFor(r.client, clients.data ?? []);
              return (
                <tr key={i} className="border-t border-line align-top">
                  <td className="py-1.5 pr-2">
                    {r.client}
                    {r.client && !c.exact && <span className="block text-soft">New client</span>}
                  </td>
                  <td className="py-1.5 pr-2">
                    {r.name}
                    {r.problem && <span className="block text-gap">{r.problem}</span>}
                  </td>
                  <td className="py-1.5 pr-2">{kinds[r.kind]}</td>
                  <td className="py-1.5">{r.number}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      {create.error && <ErrorNote error={create.error} />}
      <div className="flex justify-end gap-2">
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        <Button disabled={!fine || create.isPending} onClick={() => create.mutate()}>
          {list.length > 1 ? `Create ${list.length} matters` : "Create matter"}
        </Button>
      </div>
    </div>
  );
}

/** What a lawyer wrote about the matter, which an editor can change. */
export function MatterDetailsView({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [f, setF] = useState<Form>(blank);
  const set = (k: keyof Form) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const save = useMutation({
    mutationFn: () =>
      read(
        core.PUT("/v1/matters/{matterId}/details", {
          params: { path: { matterId: matter.id } },
          body: {
            opposingParty: f.opposing,
            court: f.court,
            caseNumber: f.number,
            clientGoal: f.goal,
            practiceAreas: areasOf(f.areas),
            matterNumber: f.matterNumber,
            ourSide: f.side,
            description: f.about,
          },
        }),
      ),
    onSuccess: async () => {
      await cache.invalidateQueries({ queryKey: ["matter", matter.id] });
      await cache.invalidateQueries({ queryKey: ["matters"] });
      setEditing(false);
    },
  });
  const shown: [string, string][] = (
    [
      ["What the client wants", matter.clientGoal],
      ["The side we act for", matter.ourSide],
      ["Practice areas", matter.practiceAreas.join(", ")],
      ["Our matter number", matter.matterNumber],
      ["Opposing party", matter.opposingParty],
      ["Court", matter.court],
      ["Case number", matter.caseNumber],
      ["Description", matter.description],
    ] as [string, string][]
  ).filter(([, v]) => v);
  return (
    <section>
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <Eyebrow as="h2">About the matter</Eyebrow>
        {canEdit(matter) && !editing && matter.status === "active" && (
          <Button
            quiet
            onClick={() => {
              setF({
                ...blank,
                opposing: matter.opposingParty,
                court: matter.court,
                number: matter.caseNumber,
                goal: matter.clientGoal,
                areas: matter.practiceAreas.join(", "),
                matterNumber: matter.matterNumber,
                side: matter.ourSide,
                about: matter.description,
              });
              setEditing(true);
            }}
          >
            Change the details
          </Button>
        )}
      </div>
      {editing ? (
        <form
          className="grid grid-cols-2 gap-4 rounded border border-line p-4"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <Field label="Opposing party" maxLength={200} value={f.opposing} onChange={set("opposing")} />
          <Field label="Court" maxLength={200} value={f.court} onChange={set("court")} />
          <Field label="Case number" maxLength={100} value={f.number} onChange={set("number")} />
          <Details f={f} set={set} />
          {save.error && (
            <div className="col-span-2">
              <ErrorNote error={save.error} />
            </div>
          )}
          <div className="col-span-2 flex justify-end gap-2">
            <Button quiet onClick={() => setEditing(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={save.isPending}>
              Save
            </Button>
          </div>
        </form>
      ) : shown.length === 0 ? (
        <p className="m-0 text-soft">Nothing more has been written about this matter.</p>
      ) : (
        <dl className="m-0 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5">
          {shown.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-soft">{k}</dt>
              <dd className="m-0 whitespace-pre-wrap">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}
