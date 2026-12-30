import { ApiError, referenceOf, core, read } from "@legalai/api-client";
import { useMutation } from "@tanstack/react-query";
import { Button, Download, ErrorNote } from "./ui";

const kinds = { excel: { label: "Excel", end: "xlsx" }, word: { label: "Word", end: "docx" } } as const;

/** A file name any computer accepts. */
export const fileName = (name: string) =>
  name
    // biome-ignore lint/suspicious/noControlCharactersInRegex: control characters are what this takes out of a file name
    .replace(/[\\/:*?"<>|\u0000-\u001f]+/g, " ")
    .replace(/\s+/g, " ")
    .trim()
    .slice(0, 100) || "export";

function keep(file: Blob, name: string) {
  const url = URL.createObjectURL(file);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

/** Saves a file of the matter as it is. The link lasts a minute, so it is used at once and without our cookies. */
export function SaveFile({
  matterId,
  id,
  name,
  label = "Save",
  quiet = true,
}: {
  matterId: string;
  id: string;
  name: string;
  label?: string;
  quiet?: boolean;
}) {
  const save = useMutation({
    mutationFn: async () => {
      const link = await read(
        core.POST("/v1/matters/{matterId}/files/{fileId}/link", {
          params: { path: { matterId, fileId: id }, query: { save: true } },
        }),
      );
      const got = await fetch(link.url, { credentials: "omit", referrerPolicy: "no-referrer", cache: "no-store" });
      if (!got.ok) throw new Error("the file could not be fetched");
      const end = /\.\w+$/.exec(name)?.[0] ?? "";
      keep(await got.blob(), fileName(name.slice(0, name.length - end.length)) + end);
    },
  });
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      <Button quiet={quiet} disabled={save.isPending} aria-label={`${label} ${name}`} onClick={() => save.mutate()}>
        <Download size={13} aria-hidden />
        {label}
      </Button>
      {save.error && <ErrorNote error={save.error} />}
    </span>
  );
}

/** Saves what is shown as a file. The server writes it to the activity log first. */
export function ExportButtons({
  path,
  name,
  service = "agents",
  query = "",
  only,
  label,
}: {
  path: string;
  name: string;
  service?: "agents" | "core";
  query?: string;
  only?: keyof typeof kinds;
  /** What the button says, when "Word" is not enough. */
  label?: string;
}) {
  const save = useMutation({
    mutationFn: async (as: keyof typeof kinds) => {
      const r = await fetch(`/api/${service}${path}?${only ? query : `as=${as}`}`);
      if (!r.ok) throw new ApiError(r.status, referenceOf(r));
      keep(await r.blob(), `${fileName(name)}.${kinds[as].end}`);
    },
  });
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      {(Object.keys(kinds) as (keyof typeof kinds)[])
        .filter((k) => !only || k === only)
        .map((k) => (
          <Button
            key={k}
            quiet
            disabled={save.isPending}
            aria-label={label ? `${label}, as ${kinds[k].label}` : `Save as ${kinds[k].label}`}
            onClick={() => save.mutate(k)}
          >
            <Download size={13} aria-hidden />
            {label ?? kinds[k].label}
          </Button>
        ))}
      {save.error && <ErrorNote error={save.error} />}
    </span>
  );
}
