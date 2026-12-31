import {
  ApiError,
  core,
  type LinkContents,
  type LinkProblem,
  type MatterFile,
  type MicrosoftCode,
  type MicrosoftEnd,
  type MicrosoftState,
  read,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Button, ErrorNote, Field, Label, Waiting } from "./ui";

const useMicrosoft = () =>
  useQuery<MicrosoftState>({ queryKey: ["microsoft"], queryFn: () => read(core.GET("/v1/microsoft")) });

/** Files can come from SharePoint and OneDrive here at all. */
export const useHasMicrosoft = () => !!useMicrosoft().data?.ready;

const ends: Record<Exclude<MicrosoftEnd["state"], "waiting" | "connected">, string> = {
  declined: "The sign-in was refused at Microsoft. Nothing was connected.",
  expired: "The code ran out. Ask for a new one.",
  other_account:
    "That Microsoft account has another address than yours in legalAI. Sign in with your own work account.",
  other_firm: "That account belongs to another Microsoft 365 than the firm's.",
};

/** Asks for a one-time code and waits until it was typed on Microsoft's own page. */
function Connect({ whose, children }: { whose: "firm" | "me"; children: string }) {
  const cache = useQueryClient();
  const [code, setCode] = useState<MicrosoftCode | null>(null);
  const [end, setEnd] = useState<keyof typeof ends | null>(null);
  const start = useMutation({
    mutationFn: () => read(whose === "firm" ? core.POST("/v1/microsoft/firm") : core.POST("/v1/microsoft/me")),
    onMutate: () => setEnd(null),
    onSuccess: setCode,
    onError: () => cache.invalidateQueries({ queryKey: ["microsoft"] }), // another admin may have been quicker
  });
  useEffect(() => {
    if (!code) return;
    let left = false;
    let timer = 0;
    const later = () => {
      timer = window.setTimeout(ask, code.pause * 1000);
    };
    const ask = async () => {
      let state: MicrosoftEnd["state"] = "waiting";
      try {
        state = (await read(core.POST("/v1/microsoft/finish"))).state;
      } catch {
        // Asked again until the code runs out.
      }
      if (left) return;
      if (state === "waiting" && Date.now() > Date.parse(code.ends)) state = "expired";
      if (state === "waiting") return later();
      setCode(null);
      if (state === "connected") await cache.invalidateQueries({ queryKey: ["microsoft"] });
      else setEnd(state);
    };
    later();
    return () => {
      left = true;
      window.clearTimeout(timer);
    };
  }, [code, cache]);

  if (code)
    return (
      <div role="status" className="rounded border border-line bg-side px-4 py-3 text-[13px]">
        <p className="m-0">
          Open{" "}
          <a href={code.address} target="_blank" rel="noreferrer" className="text-ink">
            Microsoft's sign-in page
          </a>{" "}
          and type this code there:
        </p>
        <p className="mx-0 my-2 font-mono text-xl tracking-widest select-all">{code.code}</p>
        <p className="m-0 text-soft">
          Use your own work account. legalAI never sees your password. Don't type a code that someone else sent you.
        </p>
        <Button quiet className="mt-3" onClick={() => setCode(null)}>
          Cancel
        </Button>
      </div>
    );
  return (
    <>
      <Button disabled={start.isPending} onClick={() => start.mutate()}>
        {children}
      </Button>
      {end && (
        <p role="alert" className="m-0 mt-2 text-sm text-warn">
          {ends[end]}
        </p>
      )}
      {start.error && !(start.error instanceof ApiError && start.error.status === 409) && (
        <ErrorNote error={start.error} />
      )}
    </>
  );
}

function Disconnect({ whose, warning }: { whose: "firm" | "me"; warning: string }) {
  const cache = useQueryClient();
  const [sure, setSure] = useState(false);
  const go = useMutation({
    mutationFn: () => read(whose === "firm" ? core.DELETE("/v1/microsoft/firm") : core.DELETE("/v1/microsoft/me")),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["microsoft"] }),
  });
  if (!sure)
    return (
      <Button quiet onClick={() => setSure(true)}>
        Disconnect
      </Button>
    );
  return (
    <>
      <p className="m-0 mb-2 text-sm">{warning}</p>
      <div className="flex gap-2">
        <Button disabled={go.isPending} onClick={() => go.mutate()}>
          Yes, disconnect
        </Button>
        <Button quiet onClick={() => setSure(false)}>
          Cancel
        </Button>
      </div>
      {go.error && <ErrorNote error={go.error} />}
    </>
  );
}

const day = new Intl.DateTimeFormat("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" });

/** The firm's Microsoft 365, for admins. */
export function FirmMicrosoft() {
  const now = useMicrosoft();
  if (now.isPending) return <Waiting>Loading…</Waiting>;
  if (now.error) return <ErrorNote error={now.error} retry={() => void now.refetch()} />;
  const { ready, firm, at, by } = now.data;
  return (
    <div className="mb-6">
      <p className="mt-0 mb-3 text-soft">
        Lets lawyers add files to a matter from a SharePoint or OneDrive link. Each lawyer then connects their own
        account and can add only what that account opens. legalAI reads there and never writes.
      </p>
      {!ready ? (
        <p className="m-0 text-soft">This installation isn't registered with Microsoft yet.</p>
      ) : firm ? (
        <>
          <p className="mt-0 mb-3">
            <Label look="ok">Connected</Label>{" "}
            <span className="text-soft">
              by {by}
              {at && `, ${day.format(new Date(at))}`}
            </span>
          </p>
          <Disconnect
            whose="firm"
            warning="Everyone's Microsoft account is disconnected from legalAI. Files already added stay."
          />
        </>
      ) : (
        <Connect whose="firm">Connect Microsoft 365</Connect>
      )}
    </div>
  );
}

/** A person's own account at the firm's Microsoft 365. */
export function MyMicrosoft() {
  const now = useMicrosoft();
  if (!now.data?.ready) return null;
  const { firm, mine, address } = now.data;
  return (
    <section aria-labelledby="microsoft">
      <h2 id="microsoft" className="m-0 text-[15px] font-semibold">
        SharePoint and OneDrive
      </h2>
      {mine ? (
        <>
          <p className="m-0 mt-1 mb-3 text-sm text-soft">
            Connected as {address}. You can add files from links that this account opens.
          </p>
          <Disconnect whose="me" warning="legalAI forgets your Microsoft account. Files you already added stay." />
        </>
      ) : (
        <>
          <p className="m-0 mt-1 mb-3 text-sm text-soft">
            {firm
              ? "Connect your work account to add files to a matter from a link. legalAI can only read, and only what you can open yourself."
              : "A firm admin has to connect the firm's Microsoft 365 first, in Control center under Sign-in."}
          </p>
          {firm && <Connect whose="me">Connect my account</Connect>}
        </>
      )}
    </section>
  );
}

const problems: Record<Exclude<LinkProblem, "">, string> = {
  signed_out: "Microsoft wants you to sign in again. Connect your account once more, then show the files.",
  no_access: "Your Microsoft account can't open this link, or nothing is there any more.",
  not_a_link: "This isn't a link to a file or folder in SharePoint or OneDrive for work.",
  too_many: "This folder holds more than 500 files, or too many folders. Use a link to a folder inside it.",
  needs_account: "This link opens only for people who are signed in to Microsoft.",
};
const leftOut = {
  type: "Not a kind of file legalAI reads",
  size: "Empty, larger than 200 MB, or of unknown size",
  malware: "Microsoft found malware",
};
const size = (n: number) =>
  n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`;

/** Adds files from a link: show what is behind it, choose, add. */
export function FromLink({
  matterId,
  folderId,
  onClose,
}: {
  matterId: string;
  folderId?: string;
  onClose: () => void;
}) {
  const cache = useQueryClient();
  const state = useMicrosoft().data;
  const [link, setLink] = useState("");
  const [without, setWithout] = useState<string[]>([]);
  const params = { path: { matterId } };
  const look = useMutation<LinkContents, Error, string>({
    mutationFn: (to) => read(core.POST("/v1/matters/{matterId}/link", { params, body: { link: to } })),
    onSuccess: () => setWithout([]),
  });
  const files = look.data?.files ?? [];
  const chosen = files.filter((f) => !f.left && !without.includes(f.key));
  const add = useMutation({
    mutationFn: () =>
      read(
        core.POST("/v1/matters/{matterId}/link/files", {
          params,
          body: { link: look.variables ?? "", keys: chosen.map((f) => f.key), ...(folderId ? { folderId } : {}) },
        }),
      ),
    onSuccess: (r) => {
      if (r.problem === "") onClose();
    },
    onSettled: () => cache.invalidateQueries({ queryKey: ["files", matterId] }),
  });
  const problem = add.data?.problem || look.data?.problem;
  const busy = look.isPending || add.isPending;
  return (
    <section aria-label="Add from a SharePoint link" className="mb-6 rounded border border-line px-4 py-3">
      <form
        className="flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add.reset();
          if (link.trim() && !busy) look.mutate(link.trim());
        }}
      >
        <div className="min-w-0 flex-1">
          <Field
            label="Link to a file or folder in SharePoint or OneDrive"
            required
            maxLength={2000}
            autoComplete="off"
            value={link}
            onChange={(e) => {
              setLink(e.target.value);
              look.reset();
              add.reset();
            }}
          />
        </div>
        <Button type="submit" quiet={files.length > 0} disabled={busy || !link.trim()}>
          Show files
        </Button>
        <Button quiet onClick={onClose}>
          Close
        </Button>
      </form>
      {state && !state.mine && !problem && (
        <p className="m-0 mt-2 text-[13px] text-soft">
          Your Microsoft account isn't connected, so only a link that anyone may open works.
        </p>
      )}
      {look.isPending && <Waiting>Looking at the link…</Waiting>}
      {look.error && <ErrorNote error={look.error} />}
      {problem && (
        <div role="alert" className="mt-3 text-sm">
          <p className="m-0 mb-2 text-warn">{problems[problem]}</p>
          {(problem === "needs_account" || problem === "signed_out") &&
            (state?.firm ? (
              <Connect whose="me">Connect my account</Connect>
            ) : (
              <p className="m-0 text-soft">
                A firm admin has to connect the firm's Microsoft 365 first, in Control center under Sign-in.
              </p>
            ))}
        </div>
      )}
      {look.data && !problem && files.length === 0 && <p className="m-0 mt-3 text-soft">This folder is empty.</p>}
      {files.length > 0 && !problem && (
        <>
          <ul aria-label="Files behind the link" className="m-0 mt-3 max-h-[45vh] list-none overflow-y-auto p-0">
            {files.map((f) => (
              <li key={f.key} className="border-t border-line py-2">
                <label className="flex items-baseline gap-2.5">
                  <input
                    type="checkbox"
                    disabled={!!f.left || add.isPending}
                    checked={!f.left && !without.includes(f.key)}
                    onChange={(e) =>
                      setWithout((w) => (e.target.checked ? w.filter((k) => k !== f.key) : [...w, f.key]))
                    }
                  />
                  <span className={`min-w-0 truncate ${f.left ? "text-soft" : ""}`}>{f.name}</span>
                  <span className="min-w-0 truncate text-[13px] text-soft">{f.path}</span>
                  <span className="ml-auto shrink-0 text-[13px] text-soft">
                    {f.left ? leftOut[f.left] : f.bytes > 0 && size(f.bytes)}
                  </span>
                </label>
              </li>
            ))}
          </ul>
          <div className="mt-3 flex flex-wrap items-center gap-3 border-t border-line pt-3">
            <Button disabled={busy || chosen.length === 0} onClick={() => add.mutate()}>
              {add.isPending ? "Adding…" : `Add ${chosen.length} ${chosen.length === 1 ? "file" : "files"}`}
            </Button>
            <span className="text-[13px] text-soft">
              Copied into the matter once. A later change in SharePoint doesn't reach legalAI.
            </span>
          </div>
          {add.error && <ErrorNote error={add.error} />}
        </>
      )}
    </section>
  );
}

/** Where a file came from, when nobody uploaded it. */
export function CameFrom({ d }: { d: MatterFile }) {
  if (!d.cameFrom) return null;
  const { place, page } = d.cameFrom;
  return (
    <span className="shrink-0 text-sm text-soft">
      from{" "}
      {/^https?:\/\//.test(page) ? (
        <a href={page} target="_blank" rel="noreferrer" className="text-soft">
          {place}
        </a>
      ) : (
        place
      )}
    </span>
  );
}
