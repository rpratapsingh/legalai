import { core, type NewSyncKey, read, type SignIn } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { FirmMicrosoft } from "./microsoft";
import { Button, Eyebrow, Mark, ErrorNote, SignInForm, Waiting } from "./ui";

export function SignInPage() {
  return (
    <main className="mx-auto mt-24 max-w-sm p-6">
      <Mark size={32} />
      <h1 className="mt-4 mb-0 text-2xl font-semibold tracking-tight">legalAI</h1>
      <p className="mt-1 mb-6 text-soft">Legal research and case work, with every source checked.</p>
      <SignInForm />
    </main>
  );
}

const when = (iso?: string) =>
  iso
    ? new Date(iso).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Kolkata" })
    : "";

/** How the firm signs in, and the keys for its directory. For admins. */
export function SignInSettings() {
  const cache = useQueryClient();
  const now = useQuery<SignIn>({ queryKey: ["sign-in"], queryFn: () => read(core.GET("/v1/sign-in")) });
  const [made, setMade] = useState<NewSyncKey | null>(null);
  const [copied, setCopied] = useState(false);
  const settle = () => cache.invalidateQueries({ queryKey: ["sign-in"] });
  const make = useMutation({
    mutationFn: () => read(core.POST("/v1/sync-keys")),
    onSuccess: (k) => {
      setMade(k);
      setCopied(false);
      return settle();
    },
  });
  if (now.isPending) return <Waiting>Loading…</Waiting>;
  if (now.error) return <ErrorNote error={now.error} retry={() => void now.refetch()} />;
  return (
    <>
      <Eyebrow className="mb-1">Login</Eyebrow>
      <Ways now={now.data} onDone={settle} />
      <Eyebrow className="mb-1">SharePoint and OneDrive</Eyebrow>
      <FirmMicrosoft />
      <Eyebrow className="mb-1">User sync</Eyebrow>
      <p className="mt-0 mb-3 text-soft">
        Let your directory, such as Entra ID or Okta, add and remove people and groups by itself. Someone who leaves is
        signed out at once. It can never make an admin.
      </p>
      <dl className="m-0 mb-4 text-[13px]">
        <dt className="text-soft">Address for your directory (SCIM 2.0)</dt>
        <dd className="m-0">
          <code className="break-all">{window.location.origin}/api/core/v1/scim/v2</code>
        </dd>
      </dl>
      {made && (
        <div role="status" className="mb-4 rounded border border-line bg-side px-4 py-3 text-[13px]">
          <p className="m-0 mb-2 font-medium">Copy this key now. It is not shown again.</p>
          <code className="block break-all">{made.key}</code>
          <div className="mt-2 flex gap-2">
            <Button onClick={() => void navigator.clipboard.writeText(made.key).then(() => setCopied(true))}>
              {copied ? "Copied" : "Copy"}
            </Button>
            <Button quiet onClick={() => setMade(null)}>
              I have saved it
            </Button>
          </div>
        </div>
      )}
      <ul className="m-0 mb-4 list-none p-0">
        {now.data.keys.map((k) => (
          <KeyLine key={k.id} k={k} onDone={settle} />
        ))}
      </ul>
      {!made && (
        <Button quiet disabled={make.isPending} onClick={() => make.mutate()}>
          {now.data.keys.length ? "Make another key" : "Make a key"}
        </Button>
      )}
      {make.error && <ErrorNote error={make.error} />}
    </>
  );
}

const wayNames = { microsoft: "Microsoft", google: "Google" };

/** Which ways count for this firm. Our staff set them; an admin may ask for a code. */
function Ways({ now, onDone }: { now: SignIn; onDone: () => Promise<unknown> }) {
  const [sure, setSure] = useState(false);
  const code = useMutation({
    mutationFn: (on: boolean) => read(core.PUT("/v1/sign-in/code", { body: { on } })),
    onSuccess: () => {
      setSure(false);
      return onDone();
    },
  });
  const line = "flex flex-wrap justify-between gap-3 border-t border-line py-2.5";
  if (now.logins.some((l) => l.provider !== "main"))
    return (
      <>
        <ul className="m-0 mb-2 list-none border-b border-line p-0">
          {now.logins.map((l) => (
            <li key={l.domain} className={line}>
              <span className="font-medium">{l.domain}</span>
              <span className="text-soft">{l.provider === "main" ? "Email and password" : `Login: ${l.provider}`}</span>
            </li>
          ))}
        </ul>
        <p className="mt-0 mb-8 text-[13px] text-soft">
          Only people with an address at these domains can sign in, and only through your own login. A password,
          Microsoft or Google does not work beside it. We change it for you, after checking that a domain is yours.
        </p>
      </>
    );
  return (
    <>
      <ul className="m-0 mb-2 list-none border-b border-line p-0">
        {now.ways.map((w) => (
          <li key={w.way + w.proof} className={line}>
            <span className="font-medium">{wayNames[w.way]}</span>
            <span className="text-soft">Only from {w.proof === "gmail.com" ? "private Gmail accounts" : w.proof}</span>
          </li>
        ))}
        {now.password && (
          <li className={line}>
            <span>
              <span className="block font-medium">Email and password</span>
              <span className="block text-[13px] text-soft">
                {now.passwordCode
                  ? "With a code from an app on the person's phone, every time."
                  : "A password alone. A stolen one opens everything that person can see."}
              </span>
            </span>
            {!sure && (
              <Button quiet onClick={() => setSure(true)}>
                {now.passwordCode ? "Stop asking for a code" : "Ask for a code as well"}
              </Button>
            )}
          </li>
        )}
        {!now.password && !now.ways.length && <li className={line}>Nobody can sign in. Ask us to set up a way.</li>}
      </ul>
      {sure && (
        <div
          role="alertdialog"
          aria-label="Change how people sign in?"
          className="mb-3 rounded bg-side px-3 py-2.5 text-[13px]"
        >
          <p className="m-0 mb-2">
            Everyone who uses a password, you too, then needs a new invitation and chooses a new password. Send the
            invitations under People right after this. You stay signed in until your session ends.
          </p>
          <Button disabled={code.isPending} onClick={() => code.mutate(!now.passwordCode)}>
            {now.passwordCode ? "Stop asking for a code" : "Ask for a code"}
          </Button>{" "}
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      )}
      {code.error && <ErrorNote error={code.error} />}
      {now.logins.length > 0 && (
        <p className="mt-0 mb-1 text-[13px] text-soft">
          Only people with an address at {now.logins.map((l) => l.domain).join(", ")} can sign in.
        </p>
      )}
      <p className="mt-0 mb-8 text-[13px] text-soft">
        We add Microsoft, Google or your own login for you, after checking that they are yours.
      </p>
    </>
  );
}

function KeyLine({ k, onDone }: { k: SignIn["keys"][number]; onDone: () => Promise<unknown> }) {
  const [sure, setSure] = useState(false);
  const end = useMutation({
    mutationFn: () => read(core.DELETE("/v1/sync-keys/{keyId}", { params: { path: { keyId: k.id } } })),
    onSuccess: onDone,
  });
  return (
    <li className="border-t border-line py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span>
          <span className="block">
            Key made by {k.createdBy} on {when(k.createdAt)}
          </span>
          <span className="block text-[13px] text-soft">
            {k.lastUsed ? `Last used ${when(k.lastUsed)}` : "Not used yet"}
          </span>
        </span>
        {!sure && (
          <Button quiet onClick={() => setSure(true)}>
            End this key
          </Button>
        )}
      </div>
      {sure && (
        <div role="alertdialog" aria-label="End this key?" className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]">
          <p className="m-0 mb-2">
            Your directory can no longer add or remove anyone with it. People and groups stay as they are.
          </p>
          <Button disabled={end.isPending} onClick={() => end.mutate()}>
            End key
          </Button>{" "}
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      )}
      {end.error && <ErrorNote error={end.error} />}
    </li>
  );
}
