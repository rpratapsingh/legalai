import type { Ending, Paragraph, Question } from "@legalai/api-client";
import { useEffect, useRef, useState } from "react";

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

/** Follows an answer as it is written. The browser reconnects by itself and
 *  continues from the last paragraph it received. */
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
    const stream = new EventSource(`/api/research/v1/questions/${question.id}/events`);
    stream.addEventListener("paragraph", (e) => {
      const p = JSON.parse((e as MessageEvent<string>).data) as Paragraph;
      setLive((l) =>
        l.paragraphs.some((x) => x.number === p.number)
          ? l
          : { ...l, lost: false, paragraphs: [...l.paragraphs, p].sort((a, b) => a.number - b.number) },
      );
    });
    stream.addEventListener("end", (e) => {
      stream.close();
      const end = JSON.parse((e as MessageEvent<string>).data) as Ending;
      setLive((l) => ({ ...l, ...end, lost: false }));
      ended.current();
    });
    stream.onerror = () => {
      // Closed means refused: signed out, or no longer on this project.
      if (stream.readyState === EventSource.CLOSED) {
        setLive((l) => ({ ...l, lost: true }));
        ended.current();
      }
    };
    return () => stream.close();
    // A saved question changes only when it has finished.
  }, [question.id, running]);
  return live;
}
