import { read, research, type SectionNotes } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { Eyebrow, Label } from "./ui";

type Note = SectionNotes["notes"][number];
const named =
  /\b(I\.?\s?P\.?\s?C|Cr\.?\s?P\.?\s?C|IEA|BNSS?|BSA|Penal Code|Criminal Procedure|Evidence Act|Sanhita|Adhiniyam)\b/i;
export const codeNames: Record<string, string> = {
  IPC: "IPC",
  CRPC: "CrPC",
  IEA: "Evidence Act",
  BNS: "BNS",
  BNSS: "BNSS",
  BSA: "BSA",
};
const list = (all: string[]) => (all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`);

/** One change in words that stay true for a split, a merger and a dropped section. */
export function changed(n: Note): string {
  const here = `Section ${n.section} ${codeNames[n.code]}`,
    there = codeNames[n.otherCode];
  if (n.others.length === 0)
    return n.incomplete
      ? `${here}: what replaced it is not settled.`
      : n.old
        ? `${here} has no counterpart in the ${there}.`
        : `${here} is new. The ${there} had no such section.`;
  const others = `${n.others.length === 1 ? "section" : "sections"} ${list(n.others.map((o) => o.section))} ${there}`;
  const topics = [...new Set(n.others.map((o) => o.topic))];
  return `${here} ${n.old ? "is now" : "replaced"} ${others}${topics.length === 1 ? `: ${topics[0]!.replace(/^./, (c) => c.toLowerCase())}` : ""}.`;
}

/** Under a finished answer: what the criminal code sections it names became. */
export function SectionNotesView({ text }: { text: string }) {
  const found = useQuery<SectionNotes>({
    queryKey: ["section-notes", text],
    enabled: named.test(text),
    staleTime: 60_000,
    queryFn: () => read(research.POST("/v1/section-notes", { body: { text: text.slice(0, 60_000) } })),
  });
  if (found.error || found.data?.checked === false)
    return (
      <p className="mt-2 text-[13px] text-soft">
        We could not check whether the criminal code sections named here have been replaced.
      </p>
    );
  if (!found.data?.notes.length) return null;
  return (
    <aside aria-label="Old and new criminal codes" className="mt-3 rounded border border-line px-3 py-2.5 text-[13px]">
      <Eyebrow>Old and new criminal codes</Eyebrow>
      <ul className="m-0 mt-1.5 list-none p-0">
        {found.data.notes.map((n) => (
          <li key={n.code + n.section} className="py-1">
            {changed(n)} {!n.confirmed && <Label look="warn">Draft, not yet reviewed</Label>}
            {n.others
              .filter((o) => o.note)
              .map((o) => (
                <span key={o.section} className="block text-soft">
                  {o.note}
                </span>
              ))}
            {n.incomplete && n.others.length > 0 && (
              <span className="block text-soft">A lawyer rejected part of this, so it may not be everything.</span>
            )}
          </li>
        ))}
      </ul>
      {found.data.rules.map((r) => (
        <p key={r.oldCode} className="m-0 mt-1.5 border-t border-line pt-1.5 text-soft">
          {r.rule || `Which cases stay under the ${codeNames[r.oldCode]} is not settled here.`}{" "}
          {r.rule && !r.confirmed && <Label look="warn">Draft, not yet reviewed</Label>}
        </p>
      ))}
    </aside>
  );
}
