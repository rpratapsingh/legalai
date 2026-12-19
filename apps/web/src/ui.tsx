import { ApiError } from "@legalai/api-client";
import type { ButtonHTMLAttributes, InputHTMLAttributes, ReactNode } from "react";

export function Button({ quiet, className = "", ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { quiet?: boolean }) {
  const look = quiet ? "border border-line bg-page text-ink hover:bg-side" : "bg-act text-on-act hover:opacity-90";
  return <button type="button" {...rest} className={`cursor-pointer rounded-md px-3 py-1.5 text-sm font-medium disabled:cursor-default disabled:opacity-50 ${look} ${className}`} />;
}

export function Field({ label, hint, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: string }) {
  return (
    <label className="block text-sm">
      <span className="text-soft">{label}</span>
      <input {...rest} className="mt-1 block w-full rounded-md border border-line bg-page px-3 py-2 text-ink" />
      {hint && <span className="mt-1 block text-soft">{hint}</span>}
    </label>
  );
}

const looks = { ok: "bg-ok-bg text-ok", warn: "bg-warn-bg text-warn", plain: "bg-side text-soft" };
export function Label({ look = "plain", children }: { look?: keyof typeof looks; children: ReactNode }) {
  return <span className={`rounded px-2 py-0.5 text-xs font-medium ${looks[look]}`}>{children}</span>;
}

export function Problem({ error, retry }: { error: unknown; retry?: () => void }) {
  const status = error instanceof ApiError ? error.status : 0;
  const text = status === 404 ? "This isn't here, or you don't have access to it." : status === 400 ? "Something in the form isn't valid. Check it and try again." : status === 401 ? "Your session ended. Sign in again." : "That didn't work. Check your connection and try again.";
  return <div role="alert" className="my-3 flex items-center gap-3 rounded-md bg-warn-bg px-3 py-2 text-sm text-warn"><span>{text}</span>{retry && <Button quiet onClick={retry}>Try again</Button>}</div>;
}

export const Waiting = ({ children }: { children: ReactNode }) => <p role="status" className="py-4 text-soft">{children}</p>;
