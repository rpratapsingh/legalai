import { core, type NewSyncKey, read, type SignIn } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Button, Eyebrow, Field, Mark, Problem, Waiting } from "./ui";

/** A plain form, so the address travels in its body and never in a link. The
 *  server sends the person on to their own firm's login. */
export function SignInPage() {
  return (
    <main className="mx-auto mt-32 max-w-sm p-6"><Mark size={32} /><h1 className="mt-4 mb-0 text-2xl font-semibold tracking-tight">legalAI</h1><p className="mt-1 mb-6 text-soft">Legal research and case work, with every source checked.</p>
      <form method="post" action="/api/core/v1/auth/login" className="flex flex-col gap-3"><Field label="Work email" type="email" name="email" autoComplete="email" required maxLength={254} /><div><Button type="submit">Sign in with your firm account</Button></div></form>
      <p className="mt-3 text-[13px] text-soft">You sign in on your firm's own page. We never see your password.</p></main>
  );
}

const when = (iso?: string) => iso ? new Date(iso).toLocaleString("en-IN", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Kolkata" }) : "";

/** How the firm signs in, and the keys for its directory. For admins. */
export function SignInSettings() {
  const cache = useQueryClient();
  const now = useQuery<SignIn>({ queryKey: ["sign-in"], queryFn: () => read(core.GET("/v1/sign-in")) });
  const [made, setMade] = useState<NewSyncKey | null>(null);
  const [copied, setCopied] = useState(false);
  const settle = () => cache.invalidateQueries({ queryKey: ["sign-in"] });
  const make = useMutation({ mutationFn: () => read(core.POST("/v1/sync-keys")), onSuccess: (k) => { setMade(k); setCopied(false); return settle(); } });
  if (now.isPending) return <Waiting>Loading…</Waiting>;
  if (now.error) return <Problem error={now.error} retry={() => void now.refetch()} />;
  return <>
    <Eyebrow className="mb-1">Login</Eyebrow>
    {now.data.logins.length === 0 ? <p className="mt-0 mb-6 text-soft">Your firm uses the standard login.</p> : <ul className="m-0 mb-2 list-none border-b border-line p-0">{now.data.logins.map((l) => <li key={l.domain} className="flex justify-between gap-3 border-t border-line py-2.5"><span className="font-medium">{l.domain}</span><span className="text-soft">Login: {l.provider}</span></li>)}</ul>}
    <p className="mt-0 mb-8 text-[13px] text-soft">Only people with an address at these domains can sign in, and only through this login. We change it for you, after checking that a domain is yours.</p>
    <Eyebrow className="mb-1">User sync</Eyebrow>
    <p className="mt-0 mb-3 text-soft">Let your directory, such as Entra ID or Okta, add and remove people and groups by itself. Someone who leaves is signed out at once. It can never make an admin.</p>
    <dl className="m-0 mb-4 text-[13px]"><dt className="text-soft">Address for your directory (SCIM 2.0)</dt><dd className="m-0"><code className="break-all">{window.location.origin}/api/core/v1/scim/v2</code></dd></dl>
    {made && <div role="status" className="mb-4 rounded border border-line bg-side px-4 py-3 text-[13px]"><p className="m-0 mb-2 font-medium">Copy this key now. It is not shown again.</p><code className="block break-all">{made.key}</code><div className="mt-2 flex gap-2"><Button onClick={() => void navigator.clipboard.writeText(made.key).then(() => setCopied(true))}>{copied ? "Copied" : "Copy"}</Button><Button quiet onClick={() => setMade(null)}>I have saved it</Button></div></div>}
    <ul className="m-0 mb-4 list-none p-0">{now.data.keys.map((k) => <KeyLine key={k.id} k={k} onDone={settle} />)}</ul>
    {!made && <Button quiet disabled={make.isPending} onClick={() => make.mutate()}>{now.data.keys.length ? "Make another key" : "Make a key"}</Button>}
    {make.error && <Problem error={make.error} />}
  </>;
}

function KeyLine({ k, onDone }: { k: SignIn["keys"][number]; onDone: () => Promise<unknown> }) {
  const [sure, setSure] = useState(false);
  const end = useMutation({ mutationFn: () => read(core.DELETE("/v1/sync-keys/{keyId}", { params: { path: { keyId: k.id } } })), onSuccess: onDone });
  return (
    <li className="border-t border-line py-2.5"><div className="flex flex-wrap items-center justify-between gap-3"><span><span className="block">Key made by {k.createdBy} on {when(k.createdAt)}</span><span className="block text-[13px] text-soft">{k.lastUsed ? `Last used ${when(k.lastUsed)}` : "Not used yet"}</span></span>{!sure && <Button quiet onClick={() => setSure(true)}>End this key</Button>}</div>
      {sure && <div role="alertdialog" aria-label="End this key?" className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]"><p className="m-0 mb-2">Your directory can no longer add or remove anyone with it. People and groups stay as they are.</p><Button disabled={end.isPending} onClick={() => end.mutate()}>End key</Button> <Button quiet onClick={() => setSure(false)}>Cancel</Button></div>}
      {end.error && <Problem error={end.error} />}</li>
  );
}
