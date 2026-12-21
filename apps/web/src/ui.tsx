import { ApiError } from "@legalai/api-client";
import { Button } from "@legalai/ui";

export * from "@legalai/ui";

export function Problem({ error, retry }: { error: unknown; retry?: () => void }) {
  const status = error instanceof ApiError ? error.status : 0;
  const text = status === 404 ? "This isn't here, or you don't have access to it." : status === 400 ? "Something in the form isn't valid. Check it and try again." : status === 401 ? "Your session ended. Sign in again." : status === 402 ? "Your firm has used its limit for this month. Ask a firm admin. Work that is running finishes." : status === 429 ? "That was a lot at once. Wait a moment and try again." : "That didn't work. Check your connection and try again.";
  return <div role="alert" className="my-3 flex items-center gap-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn"><span>{text}</span>{retry && <Button quiet onClick={retry}>Try again</Button>}</div>;
}
