import { sendKey } from "@legalai/api-client";

// The key lives in this page's memory only. Closing the panel forgets it, and the
// server forgets it when the person signs out, is deactivated or has been idle.
const valid = /^[\w-]{43}$/;
let held: string | undefined;

/** Opens our sign-in in a window of Word's, and waits for the key it hands over. */
export function signIn(): Promise<void> {
  return new Promise((done, fail) => {
    Office.context.ui.displayDialogAsync(
      new URL("dialog.html", location.href).href,
      { height: 60, width: 30, promptBeforeOpen: false },
      (r) => {
        if (r.status !== Office.AsyncResultStatus.Succeeded) return fail(new Error("closed"));
        const window = r.value;
        window.addEventHandler(Office.EventType.DialogMessageReceived, (e) => {
          if (!("message" in e) || (e.origin && e.origin !== location.origin)) return; // only our own page may give a key
          let key: unknown;
          try {
            key = (JSON.parse(e.message) as { key?: unknown }).key;
          } catch {
            /* not ours */
          }
          if (typeof key !== "string" || !valid.test(key)) return;
          held = key;
          sendKey(key);
          window.close();
          done();
        });
        window.addEventHandler(Office.EventType.DialogEventReceived, () => fail(new Error("closed")));
      },
    );
  });
}

export async function signOut(): Promise<void> {
  const key = held;
  held = undefined;
  sendKey(undefined);
  if (key)
    await fetch("/api/core/v1/auth/addin/end", {
      method: "POST",
      credentials: "omit",
      headers: { Authorization: `Bearer ${key}` },
    }).catch(() => undefined);
}
