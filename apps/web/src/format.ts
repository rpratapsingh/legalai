import type { Kind, LaterKind, LaterSummary, Source } from "@legalai/api-client";

/** Turns a standard form such as INSC:2022:1212 into what lawyers write. */
export function citation(key: string): string {
  const [series, year, a = "", b = ""] = key.split(":");
  const volume = a.startsWith("S") ? `Supp. ${a.slice(1) ? `(${a.slice(1)}) ` : ""}` : a === "0" ? "" : `${a} `;
  switch (series) {
    case "INSC":
      return `${year} INSC ${a}`;
    case "SCR":
      return `[${year}] ${volume}S.C.R. ${b}`;
    case "SCC":
      return `(${year}) ${volume}SCC ${b}`;
    case "AIR":
      return `AIR ${year} ${a} ${b}`;
    case "SCALE":
      return `(${year}) ${volume}SCALE ${b}`;
    case "HC":
      return `${year}:${a}:${b}`;
    default:
      return key;
  }
}

/** The place to look: a paragraph when the judgment numbers them, else a page. */
export function place(s: Pick<Source, "paragraph" | "page">): string {
  return s.paragraph > 0 ? `para ${s.paragraph}` : `page ${s.page}`;
}

/** Law reports print party names in capitals, which are tiring to read. */
export function caseTitle(title: string): string {
  const small = new Set(["of", "and", "the", "in", "for", "by", "versus"]);
  return title
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .map((w, i) => {
      if (w === "versus") return "v.";
      if (/^(?:[a-z]\.)+$|^\([a-z]\)$/.test(w)) return w.toUpperCase();
      return i > 0 && small.has(w) ? w : w.replace(/[a-z]/, (c) => c.toUpperCase());
    })
    .join(" ");
}

export const kinds: Record<Kind, string> = {
  litigation: "Litigation",
  due_diligence: "Due diligence",
  contract: "Contract",
  advisory: "Advisory",
};

export const day = (iso: string) =>
  new Date(iso).toLocaleDateString("en-IN", { day: "numeric", month: "short", year: "numeric" });

/** What a later judgment did, in words that stay true if a lawyer has not looked. */
const later: Record<LaterKind, string> = {
  overruled: "overruled",
  superseded: "changed by statute",
  partly_overruled: "overruled in part",
  per_incuriam: "decided per incuriam",
  disapproved: "said to be wrong",
  referred: "sent to a larger bench",
  doubted: "doubted",
};
const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const laterLabel = (kind: LaterKind, confirmed: boolean): string =>
  confirmed ? capital(later[kind]) : `Possibly ${later[kind]}, not yet reviewed`;

/** The mark beside a citation. Nothing found is not worth a mark, and the panel says it in full. */
export function laterMark(s: LaterSummary | undefined): string | undefined {
  if (!s) return undefined;
  if (!s.checked) return "Later treatment not checked";
  return s.kind ? laterLabel(s.kind, s.confirmed ?? false) : undefined;
}
