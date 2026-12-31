import { core, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { MyMicrosoft } from "./microsoft";
import { MyPreferences } from "./preferences";
import { Page } from "./shell";
import { Button, ErrorNote, Waiting } from "./ui";

const heading = "m-0 text-[15px] font-semibold";

/** What each person sets for themselves. */
export function Settings() {
  return (
    <Page>
      <h1 className="m-0 mb-6 text-2xl font-semibold tracking-tight">Settings</h1>
      <div className="grid gap-9">
        <section aria-labelledby="preferences">
          <h2 id="preferences" className={heading}>
            My preferences
          </h2>
          <MyPreferences />
        </section>
        <section aria-labelledby="skills">
          <h2 id="skills" className={heading}>
            My skills
          </h2>
          <p className="m-0 mt-1 text-sm text-soft">
            Instructions you use again and again.{" "}
            <Link to="/skills" className="text-ink">
              Open my skills
            </Link>
          </p>
        </section>
        <MyMicrosoft />
        <Password />
        <EverywhereOut />
      </div>
    </Page>
  );
}

function Password() {
  const at = useQuery<{ page: boolean }>({
    queryKey: ["password-page"],
    queryFn: () => read(core.GET("/v1/auth/password" as never)),
  });
  return (
    <section aria-labelledby="password">
      <h2 id="password" className={heading}>
        Password
      </h2>
      {at.isPending && <Waiting>Checking how you sign in…</Waiting>}
      {at.error && <ErrorNote error={at.error} retry={() => void at.refetch()} />}
      {at.data?.page && (
        // A plain form: the sign-in service's own page takes over, and we never see the password.
        <form method="post" action="/api/core/v1/auth/password">
          <p className="m-0 mt-1 mb-3 text-sm text-soft">
            The sign-in page sends a code to your email and asks for a new password. Other places where you are signed
            in stay signed in, so sign out everywhere afterwards if someone else may know the old one.
          </p>
          <Button type="submit" quiet>
            Change password
          </Button>
        </form>
      )}
      {at.data && !at.data.page && (
        <p className="m-0 mt-1 text-sm text-soft">
          Your password isn't kept here. Change it where you signed in, or ask a firm admin.
        </p>
      )}
    </section>
  );
}

function EverywhereOut() {
  const cache = useQueryClient();
  const [sure, setSure] = useState(false);
  const out = useMutation({
    mutationFn: () => read(core.DELETE("/v1/sessions")),
    onSuccess: () => {
      cache.clear();
      window.location.assign("/");
    },
  });
  return (
    <section aria-labelledby="everywhere">
      <h2 id="everywhere" className={heading}>
        Sign out everywhere
      </h2>
      <p className="m-0 mt-1 mb-3 text-sm text-soft">
        Ends every session of yours at once, on every computer and phone and in Word. This one too. Work that is running
        goes on.
      </p>
      {out.error && <ErrorNote error={out.error} />}
      {sure ? (
        <div className="flex flex-wrap gap-2">
          <Button disabled={out.isPending} onClick={() => out.mutate()}>
            Yes, sign out everywhere
          </Button>
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      ) : (
        <Button quiet onClick={() => setSure(true)}>
          Sign out everywhere
        </Button>
      )}
    </section>
  );
}
