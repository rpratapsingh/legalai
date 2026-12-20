import { ApiError } from "@legalai/api-client";
import { useMutation } from "@tanstack/react-query";
import { Button, Download, Problem } from "./ui";

const kinds = { excel: { label: "Excel", end: "xlsx" }, word: { label: "Word", end: "docx" } } as const;

/** A file name any computer accepts. */
export const fileName = (name: string) => name.replace(/[\\/:*?"<>|\u0000-\u001f]+/g, " ").replace(/\s+/g, " ").trim().slice(0, 100) || "export";

/** Saves what is shown as a file. The server writes it to the activity log first. */
export function ExportButtons({ path, name, service = "agents", query = "", only }: { path: string; name: string; service?: "agents" | "core"; query?: string; only?: keyof typeof kinds }) {
  const save = useMutation({
    mutationFn: async (as: keyof typeof kinds) => {
      const r = await fetch(`/api/${service}${path}?${only ? query : `as=${as}`}`);
      if (!r.ok) throw new ApiError(r.status);
      const url = URL.createObjectURL(await r.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = `${fileName(name)}.${kinds[as].end}`;
      a.click();
      URL.revokeObjectURL(url);
    },
  });
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      {(Object.keys(kinds) as (keyof typeof kinds)[]).filter((k) => !only || k === only).map((k) => <Button key={k} quiet disabled={save.isPending} aria-label={`Save as ${kinds[k].label}`} onClick={() => save.mutate(k)}><Download size={13} aria-hidden />{kinds[k].label}</Button>)}
      {save.error && <Problem error={save.error} />}
    </span>
  );
}
