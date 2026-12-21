import { Button, Field, Mark } from "@legalai/ui";
import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import "./styles.css";

/** Runs in a window of its own, where our normal sign-in works. */
export function Dialog() {
  const [state, setState] = useState<"asking" | "signed-out" | "broken" | "done">("asking");
  const ask = () => {
    setState("asking");
    fetch("/api/core/v1/auth/addin", { method: "POST" }).then(async (r) => {
      if (r.status === 401) return setState("signed-out");
      if (!r.ok) throw new Error();
      const { key } = (await r.json()) as { key: string }, message = JSON.stringify({ key });
      // Without this option Word gives the message only to a page of the same address.
      if (Office.context.requirements.isSetSupported("DialogOrigin", "1.1")) Office.context.ui.messageParent(message, { targetOrigin: location.origin });
      else Office.context.ui.messageParent(message);
      setState("done");
    }).catch(() => setState("broken"));
  };
  useEffect(ask, []);
  return (
    <main className="mx-auto max-w-[340px] px-5 py-10 text-sm">
      <h1 className="m-0 mb-1 flex items-center gap-2 text-xl font-semibold"><Mark size={22} />legalAI</h1>
      {state === "asking" && <p role="status" className="text-soft">One moment…</p>}
      {state === "done" && <p role="status" className="text-soft">You are signed in. Go back to Word.</p>}
      {state === "broken" && <><p role="alert" className="text-warn">That didn't work. Check your connection and try again.</p><Button onClick={ask}>Try again</Button></>}
      {state === "signed-out" && <form method="post" action="/api/core/v1/auth/login" className="mt-4 flex flex-col gap-3"><input type="hidden" name="to" value="word" /><Field label="Work email" name="email" type="email" required autoFocus autoComplete="username" /><div><Button type="submit">Sign in with your firm account</Button></div><p className="m-0 text-[13px] text-soft">You sign in on your firm's own page. We never see your password.</p></form>}
    </main>
  );
}

const root = document.getElementById("root");
if (root) void Office.onReady(() => createRoot(root).render(<Dialog />));
