import { core, type Document } from "@legalai/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useRef, useState } from "react";
import { Button, Field } from "./ui";

/** Asks for a locked file's password. The password stays in the box until it is
 *  sent, and is then cleared. It never goes into the app's own state or cache. */
export function Unlock({ projectId, d }: { projectId: string; d: Document }) {
  const cache = useQueryClient();
  const box = useRef<HTMLInputElement>(null);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const send = async (e: FormEvent) => {
    e.preventDefault();
    const typed = box.current;
    if (busy || !typed?.value) return;
    setBusy(true);
    setProblem("");
    try {
      const sent = core.POST("/v1/projects/{projectId}/documents/{documentId}/unlock", {
        params: { path: { projectId, documentId: d.id } },
        body: { password: typed.value },
      });
      typed.value = "";
      const { error, response } = await sent;
      if (response.ok || response.status === 404)
        await cache.invalidateQueries({ queryKey: ["documents", projectId] }); // a colleague may have been first
      else setProblem(explain(error));
    } catch {
      setProblem(explain(undefined));
    }
    setBusy(false);
    box.current?.focus();
  };
  if (!asking)
    return (
      <Button quiet onClick={() => setAsking(true)}>
        Enter password
      </Button>
    );
  return (
    <form onSubmit={send} className="w-full max-w-sm">
      <Field
        ref={box}
        type="password"
        label={`Password for ${d.name}`}
        autoComplete="off"
        maxLength={500}
        autoFocus
        hint="Used once to open this file. It is not saved."
      />
      {problem && (
        <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
          {problem}
        </p>
      )}
      <div className="mt-2 flex gap-2">
        <Button type="submit" disabled={busy}>
          {busy ? "Unlocking…" : "Unlock"}
        </Button>
        <Button
          quiet
          disabled={busy}
          onClick={() => {
            setAsking(false);
            setProblem("");
          }}
        >
          Cancel
        </Button>
      </div>
    </form>
  );
}

function explain(said: { reason: string; triesLeft: number } | { minutes: number } | undefined): string {
  if (said && "minutes" in said)
    return `Too many wrong passwords. Try again in ${said.minutes} ${said.minutes === 1 ? "minute" : "minutes"}.`;
  if (!said || !("reason" in said)) return "The file couldn't be unlocked just now. Try again in a moment.";
  if (said.reason === "unreadable")
    return "This file can't be unlocked here. Ask for a copy without a password and add that.";
  return `That password didn't open the file. ${said.triesLeft === 0 ? "No tries are left for now. Wait 15 minutes." : `${said.triesLeft} ${said.triesLeft === 1 ? "try" : "tries"} left.`}`;
}
