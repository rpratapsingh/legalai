import { useEffect, useState } from "react";
import { Button, Field } from "./index";

const brands = {
  microsoft: {
    name: "Microsoft",
    mark: (
      <>
        <path fill="#f25022" d="M1 1h7.5v7.5H1z" />
        <path fill="#7fba00" d="M9.5 1H17v7.5H9.5z" />
        <path fill="#00a4ef" d="M1 9.5h7.5V17H1z" />
        <path fill="#ffb900" d="M9.5 9.5H17V17H9.5z" />
      </>
    ),
  },
  google: {
    name: "Google",
    mark: (
      <>
        <path
          fill="#4285f4"
          d="M17 9.2c0-.6-.1-1.1-.2-1.6H9.2v3.1h4.4a3.8 3.8 0 0 1-1.6 2.4v2h2.6C16.100 13.700 17 11.600 17 9.200z"
        />
        <path
          fill="#34a853"
          d="M9.200 17c2.200 0 4-.700 5.300-1.900l-2.600-2c-.700.500-1.600.800-2.700.800-2.100 0-3.900-1.400-4.500-3.300H2v2.100A8 8 0 0 0 9.200 17z"
        />
        <path fill="#fbbc05" d="M4.700 10.600a4.800 4.800 0 0 1 0-3.100V5.400H2a8 8 0 0 0 0 7.300z" />
        <path
          fill="#ea4335"
          d="M9.200 4.200c1.200 0 2.200.400 3.100 1.200l2.300-2.300A8 8 0 0 0 2 5.400l2.700 2.100c.600-1.900 2.400-3.300 4.500-3.300z"
        />
      </>
    ),
  },
};

/** Every way to sign in. A plain form, so an address travels in its body and never in
 *  a link. The server decides which way counts for which firm; this only offers them. */
export function SignInForm({ to }: { to?: "word" }) {
  const [ways, setWays] = useState<Partial<Record<keyof typeof brands, boolean>>>({});
  useEffect(() => {
    fetch("/api/core/v1/auth/ways")
      .then(async (r) => {
        if (r.ok) setWays((await r.json()) as typeof ways);
      })
      .catch(() => undefined);
  }, []);
  const refused = new URLSearchParams(location.search).get("signin") === "refused",
    shown = (Object.keys(brands) as (keyof typeof brands)[]).filter((w) => ways[w]);
  return (
    <div className="flex flex-col gap-3">
      {refused && (
        <p role="alert" className="m-0 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
          That did not open an account. Your firm may use another way to sign in, or nobody has added you yet. Ask a
          firm admin.
        </p>
      )}
      {/* Two forms: Enter in the address must not press the first button, Microsoft. */}
      {shown.length > 0 && (
        <form method="post" action="/api/core/v1/auth/login" className="flex flex-col gap-3">
          {to && <input type="hidden" name="to" value={to} />}
          {shown.map((w) => (
            <button
              key={w}
              type="submit"
              name="way"
              value={w}
              className="flex w-full cursor-pointer items-center justify-center gap-2.5 rounded border border-line bg-page px-3 py-2 text-sm font-medium text-ink hover:bg-side"
            >
              <svg aria-hidden="true" width="18" height="18" viewBox="0 0 18 18">
                {brands[w].mark}
              </svg>
              Continue with {brands[w].name}
            </button>
          ))}
        </form>
      )}
      {shown.length > 0 && (
        <div className="my-1 flex items-center gap-3 text-[13px] text-soft">
          <span className="h-px flex-1 bg-line" />
          or
          <span className="h-px flex-1 bg-line" />
        </div>
      )}
      <form method="post" action="/api/core/v1/auth/login" className="flex flex-col gap-3">
        {to && <input type="hidden" name="to" value={to} />}
        <Field label="Work email" type="email" name="email" autoComplete="username" required maxLength={254} />
        <Button type="submit" className="justify-center">
          Continue with email
        </Button>
        <p className="m-0 text-[13px] text-soft">
          Next comes your password, or your firm's own login. We never see your password.
        </p>
      </form>
    </div>
  );
}
