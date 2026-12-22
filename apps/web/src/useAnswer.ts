import type { Ending, Paragraph, Question } from "@legalai/api-client";
import { useEffect, useRef, useState } from "react";
import { follow, numbered } from "./stream";

export type Live = {
  paragraphs: Paragraph[];
  status: Question["status"];
  removed: number;
  keywordOnly: boolean;
  lost: boolean;
};

const fromSaved = (q: Question): Live => ({
  paragraphs: q.paragraphs,
  status: q.status,
  removed: q.removed,
  keywordOnly: q.keywordOnly,
  lost: false,
});

/** Follows an answer as it is written. A dropped connection is opened again
 *  (see follow); only a refusal ends it as lost. */
export function useAnswer(question: Question, onEnd: () => void): Live {
  const [live, setLive] = useState(() => fromSaved(question));
  const ended = useRef(onEnd);
  useEffect(() => {
    ended.current = onEnd;
  });
  const running = question.status === "running";

  useEffect(() => {
    if (!running) {
      setLive(fromSaved(question));
      return;
    }
    const stop = follow(
      () => `/api/research/v1/questions/${question.id}/events`,
      {
        paragraph: (data) => {
          const p = numbered<Paragraph>(data);
          setLive((l) =>
            l.paragraphs.some((x) => x.number === p.number)
              ? l
              : { ...l, lost: false, paragraphs: [...l.paragraphs, p].sort((a, b) => a.number - b.number) },
          );
        },
        end: (data) => {
          stop();
          setLive((l) => ({ ...l, ...(data as Ending), lost: false }));
          ended.current();
        },
      },
      () => {
        // Refused: signed out, or no longer on this matter.
        setLive((l) => ({ ...l, lost: true }));
        ended.current();
      },
    );
    return stop;
    // A saved question changes only when it has finished.
  }, [question.id, running]);
  return live;
}
