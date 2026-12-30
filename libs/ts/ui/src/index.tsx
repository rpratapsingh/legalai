// Parts shared by the web app and, later, the Word and Google Docs add-ins.
// They know nothing about matters, models or the API.
import { ArrowLeft, ArrowUp, X } from "lucide-react";
import type { ButtonHTMLAttributes, InputHTMLAttributes, ReactNode, Ref } from "react";

export {
  ArrowLeft,
  ArrowUpDown,
  Bell,
  BookOpen,
  Check,
  ChevronDown,
  Circle,
  CircleDot,
  ChevronRight,
  Download,
  Flag,
  LayoutGrid,
  LoaderCircle,
  Menu,
  MessagesSquare,
  Paperclip,
  Search,
  Settings,
  SquarePen,
  Star,
  TriangleAlert,
  X,
} from "lucide-react";

export function Button({
  quiet,
  className = "",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { quiet?: boolean }) {
  const look = quiet
    ? "border border-line bg-page text-ink hover:bg-side"
    : "border border-act bg-act text-on-act hover:opacity-85";
  return (
    <button
      type="button"
      {...rest}
      className={`inline-flex cursor-pointer items-center gap-1.5 rounded px-3 py-1.5 text-[13px] font-medium disabled:cursor-default disabled:opacity-50 ${look} ${className}`}
    />
  );
}

/** The square black arrow. One for each reply box. */
export const Send = (rest: ButtonHTMLAttributes<HTMLButtonElement>) => (
  <button
    type="submit"
    aria-label="Send"
    {...rest}
    className="flex size-8 shrink-0 cursor-pointer items-center justify-center rounded bg-act text-on-act hover:opacity-85 disabled:cursor-default disabled:opacity-40"
  >
    <ArrowUp size={16} aria-hidden />
  </button>
);

export function Field({
  label,
  hint,
  ...rest
}: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: string; ref?: Ref<HTMLInputElement> }) {
  return (
    <label className="block text-[13px]">
      <span className="text-soft">{label}</span>
      <input {...rest} className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink" />
      {hint && <span className="mt-1 block text-soft">{hint}</span>}
    </label>
  );
}

const looks = {
  ok: "bg-ok-bg text-ok",
  open: "bg-open-bg text-open",
  warn: "bg-warn-bg text-warn",
  gap: "bg-gap-bg text-gap",
  plain: "bg-side text-soft",
};
export type Look = keyof typeof looks;
export const Label = ({ look = "plain", children }: { look?: Look; children: ReactNode }) => (
  <span className={`inline-block rounded px-1.5 py-0.5 text-xs font-medium ${looks[look]}`}>{children}</span>
);

/** The small spaced capitals above a group. Screen readers get normal words. */
export const Eyebrow = ({
  as: Tag = "h2",
  className = "",
  children,
}: {
  as?: "h2" | "h3" | "h4" | "p";
  className?: string;
  children: ReactNode;
}) => (
  <Tag className={`m-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-soft ${className}`}>{children}</Tag>
);

/** Something waits for the person. The words are there for those who cannot see the dot. */
export const Dot = ({ children }: { children: string }) => (
  <span title={children} className="inline-block size-1.5 shrink-0 rounded-full bg-wait">
    <span className="sr-only">{children}</span>
  </span>
);

/** Stands in for the logo until there is one. */
export const Mark = ({ size = 18 }: { size?: number }) => (
  <svg aria-hidden="true" width={size} height={size} viewBox="0 0 18 18" className="shrink-0">
    <rect width="18" height="18" rx="2" className="fill-act" />
    <path d="M5 4.5v9h8" fill="none" strokeWidth="2" className="stroke-on-act" />
    <rect x="10" y="4.5" width="3" height="3" className="fill-accent" />
  </svg>
);

/** The column on the right that opens a source or one part of the work. */
export function Panel({
  label,
  title,
  top,
  children,
  onClose,
  onBack,
}: {
  label: string;
  onBack?: () => void;
  title: ReactNode;
  top?: ReactNode;
  children: ReactNode;
  onClose: () => void;
}) {
  return (
    <aside
      aria-label={label}
      onKeyDown={(e) => e.key === "Escape" && onClose()}
      className="flex w-[380px] max-w-full shrink-0 flex-col border-l border-line bg-page max-lg:fixed max-lg:inset-y-0 max-lg:right-0 max-lg:z-20"
    >
      <div className="border-b border-line px-5 py-3">
        <div className="flex items-start gap-3">
          {onBack && (
            <button
              type="button"
              aria-label="Back"
              onClick={onBack}
              className="cursor-pointer rounded border border-line bg-page p-1.5 text-soft hover:bg-side"
            >
              <ArrowLeft size={14} aria-hidden />
            </button>
          )}
          <div className="min-w-0 flex-1">{title}</div>
          <button
            type="button"
            aria-label={`Close ${label.toLowerCase()}`}
            onClick={onClose}
            className="cursor-pointer rounded border border-line bg-page p-1.5 text-soft hover:bg-side"
          >
            <X size={14} aria-hidden />
          </button>
        </div>
        {top}
      </div>
      <div className="flex-1 overflow-y-auto px-5 pb-5">{children}</div>
    </aside>
  );
}

export const Waiting = ({ children }: { children: ReactNode }) => (
  <p role="status" className="py-4 text-soft">
    {children}
  </p>
);

export { SignInForm } from "./signin";
