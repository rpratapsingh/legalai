import { type ActSection, read, research, type Source } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { day } from "./format";
import { Eyebrow, Label, type Look, Panel, ErrorNote, Waiting } from "./ui";

type Version = ActSection["versions"][number];
const states: Record<Version["state"], { text: string; look: Look }> = {
  in_force: { text: "In force", look: "ok" },
  not_yet: { text: "Passed, not in force", look: "warn" },
  struck_down: { text: "Struck down", look: "gap" },
  omitted: { text: "Left out", look: "gap" },
  renumbered: { text: "Renumbered", look: "plain" },
  unknown: { text: "Gap in our copy", look: "warn" },
};
/** The last day a version applied: the day before the next one began. */
const last = (until: string) => day(new Date(Date.parse(until) - 86_400_000).toISOString().slice(0, 10));
const span = (v: Version) => (v.until ? `${day(v.from)} to ${last(v.until)}` : `From ${day(v.from)}`);

/** A section of an Act as it was cited, with its whole life below it. */
export function ActPanel({ source, onClose }: { source: Source; onClose: () => void }) {
  const view = useQuery<ActSection>({
    queryKey: ["act-section", source.passageId],
    queryFn: () =>
      read(research.GET("/v1/act-sections/{versionId}", { params: { path: { versionId: source.passageId } } })),
  });
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, [source.passageId]);
  const a = view.data;
  return (
    <Panel
      label="Source"
      onClose={onClose}
      title={
        <h2 ref={heading} tabIndex={-1} className="m-0 text-[15px] leading-snug font-semibold outline-none">
          {source.title}
        </h2>
      }
      top={
        <>
          <p className="my-1 text-[13px] text-soft">As it stood on {day(source.decided)}</p>
          {a?.invented && (
            <p className="my-1">
              <Label look="warn">Invented for tests, not law</Label>
            </p>
          )}
          {a?.corrected && (
            <p className="my-1 text-[13px] text-warn">
              Our copy was corrected after this was cited. The corrected text is listed below.
            </p>
          )}
        </>
      }
    >
      {view.isPending && <Waiting>Opening the source…</Waiting>}
      {view.error && <ErrorNote error={view.error} retry={() => void view.refetch()} />}
      {a && (
        <>
          <section className="my-3 border-l-2 border-act bg-side px-3 py-2">
            <p className="m-0 mb-1 text-xs">
              Cited · {span(a.cited)} · {states[a.cited.state].text}
            </p>
            <p className="m-0 text-sm font-medium">{a.heading}</p>
            {a.cited.text && <p className="m-0 mt-1 text-sm whitespace-pre-line wrap-anywhere">{a.cited.text}</p>}
            {a.cited.changedBy && <p className="m-0 mt-1 text-[13px] text-soft">{a.cited.changedBy}</p>}
          </section>
          <Eyebrow className="mt-5">Every version we hold</Eyebrow>
          <ol className="m-0 mt-1 list-none p-0">
            {a.versions.map((v) => (
              <li key={v.id} className="border-t border-line py-2 text-[13px]">
                <p className="m-0 flex flex-wrap items-center gap-2">
                  <span className="font-medium">{span(v)}</span>
                  <Label look={states[v.state].look}>
                    {states[v.state].text}
                    {v.became && `, now section ${v.became}`}
                  </Label>
                </p>
                {v.changedBy && <p className="m-0 mt-0.5 text-soft">{v.changedBy}</p>}
                {v.text && v.id !== a.cited.id && (
                  <p className="m-0 mt-1 whitespace-pre-line wrap-anywhere">{v.text}</p>
                )}
              </li>
            ))}
          </ol>
          <p className="mt-3 mb-0 text-xs text-soft">
            Text from{" "}
            {/^https:/.test(a.sourceUrl) ? (
              <a href={a.sourceUrl} target="_blank" rel="noreferrer" className="text-ink">
                {a.source}
              </a>
            ) : (
              a.source
            )}
            . Amendments were checked until {day(a.checkedUntil)}; later ones may be missing.
          </p>
        </>
      )}
    </Panel>
  );
}
