import type { Source } from "@legalai/api-client";
import { Sources, Warning } from "./answer";
import { Eyebrow, Label } from "./ui";
import type { View } from "./useTask";

const strengths = {
  strong: { look: "gap", words: "Strong point" },
  fair: { look: "warn", words: "Fair point" },
  weak: { look: "plain", words: "Weak point" },
} as const;

/** What the other side could argue, each point with our reply. */
export function CounterpointList({ all, onSource }: { all: View["counterpoints"]; onSource: (s: Source) => void }) {
  if (all.length === 0) return null;
  return (
    <section aria-label="Counterview" className="mt-3">
      <p className="mt-0 mb-3 text-[13px] text-soft">
        What the other side could argue, and what we can answer. How strong a point is, is the AI's view; “strong” also
        needs a word-for-word quote and more than one source.
      </p>
      {all.map((p) => (
        <article key={p.number} className="mb-4 rounded border border-line p-4">
          <div className="mb-1.5 flex items-center justify-between gap-3">
            <Eyebrow as="h3">They could argue</Eyebrow>
            <Label look={strengths[p.counterpoint.strength].look}>{strengths[p.counterpoint.strength].words}</Label>
          </div>
          <p className="m-0">{p.text}</p>
          <Warning text={p.warning} />
          <Sources all={p.sources} onSource={onSource} />
          <Eyebrow as="h4" className="mt-4 mb-1.5">
            Our reply
          </Eyebrow>
          {p.counterpoint.reply ? (
            <>
              <p className="m-0">{p.counterpoint.reply.text}</p>
              <Warning text={p.counterpoint.reply.warning} />
              <Sources all={p.counterpoint.reply.sources} onSource={onSource} />
            </>
          ) : (
            <p className="m-0 text-warn">No reply of ours held up against a source. Look at this one first.</p>
          )}
        </article>
      ))}
    </section>
  );
}
