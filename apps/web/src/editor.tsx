import type { WrittenBlock } from "@legalai/api-client";
import { type Editor, Extension, mergeAttributes, Node } from "@tiptap/core";
import type { Node as Written } from "@tiptap/pm/model";
import { Plugin } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import { EditorContent, useEditor, useEditorState } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import { type ReactNode, type RefObject, useEffect, useImperativeHandle, useMemo, useRef } from "react";
import { flatLists, fromDoc, isOpen, rightAbout, saidRight, type Standing, standings, toDoc } from "./words";

/** One point of a list. Its number is counted by the style sheet, as Word counts it. */
const Point = Node.create({
  name: "point",
  group: "block",
  content: "inline*",
  addAttributes: () => ({
    kind: {
      default: "bullet",
      parseHTML: (e) => (e.dataset.list === "numbered" ? "numbered" : "bullet"),
      renderHTML: (a) => ({ "data-list": a.kind }),
    },
    level: {
      default: 1,
      parseHTML: (e) => Math.min(Math.max(Number(e.dataset.level) || 1, 1), 3),
      renderHTML: (a) => ({ "data-level": a.level }),
    },
  }),
  parseHTML: () => [{ tag: "p[data-list]", priority: 60 }],
  renderHTML: ({ HTMLAttributes }) => ["p", mergeAttributes(HTMLAttributes), 0],
  addKeyboardShortcuts() {
    const here = () => {
      const { $from, empty } = this.editor.state.selection;
      return $from.parent.type.name === "point"
        ? { node: $from.parent, atStart: empty && $from.parentOffset === 0 }
        : undefined;
    };
    const deeper = (by: number) => () => {
      const at = here();
      if (!at) return false; // Tab goes on to the next button, as everywhere else
      return this.editor.commands.updateAttributes("point", {
        level: Math.min(Math.max(at.node.attrs.level + by, 1), 3),
      });
    };
    return {
      Enter: () => {
        const at = here();
        if (!at) return false;
        if (at.node.content.size === 0) return this.editor.commands.setNode("paragraph");
        const { kind, level } = at.node.attrs;
        return this.editor.chain().splitBlock().setNode("point", { kind, level }).run();
      },
      Backspace: () => (here()?.atStart ? this.editor.commands.setNode("paragraph") : false),
      Tab: deeper(1),
      "Shift-Tab": deeper(-1),
    };
  },
});

/** Which saved block a paragraph is, and the words the lawyer said are right.
 *  Neither is copied when a paragraph is split or pasted. */
const Identity = Extension.create({
  name: "identity",
  addGlobalAttributes: () => [
    {
      types: ["paragraph", "heading", "point"],
      attributes: {
        blockId: { default: null, keepOnSplit: false, rendered: false, parseHTML: () => null },
        right: { default: null, keepOnSplit: false, rendered: false, parseHTML: () => null },
      },
    },
  ],
});

type Judge = ReturnType<typeof standings>;
const wordsIn = (n: Written) => n.textBetween(0, n.content.size, "\n", "\n");
const judged = (judge: Judge, n: Written) => judge(n.attrs.blockId, wordsIn(n), saidRight(n.attrs.right, wordsIn(n)));

/** Draws the line beside each paragraph that is open or has a source, and lets nothing
 *  change while a save is under way: a change then would belong to neither version. */
const guard = (judge: RefObject<Judge>, held: RefObject<boolean>) =>
  Extension.create({
    name: "guard",
    addProseMirrorPlugins: () => [
      new Plugin({
        filterTransaction: (tr) => !tr.docChanged || !held.current || !!tr.getMeta("saved"),
        props: {
          decorations: ({ doc }) => {
            const out: Decoration[] = [];
            doc.forEach((node, at) => {
              const s = judged(judge.current, node);
              const as = isOpen(s) ? "doc-check" : s.state === "sourced" ? "doc-sourced" : "";
              if (as) out.push(Decoration.node(at, at + node.nodeSize, { class: as }));
            });
            return DecorationSet.create(doc, out);
          },
        },
      }),
    ],
  });

const kit = StarterKit.configure({
  heading: { levels: [1, 2, 3] },
  blockquote: false,
  bulletList: false,
  code: false,
  codeBlock: false,
  dropcursor: false,
  gapcursor: false,
  horizontalRule: false,
  link: false,
  listItem: false,
  listKeymap: false,
  orderedList: false,
  strike: false,
  trailingNode: false,
});

export type EditorHandle = {
  /** The words to save. From here on nothing changes until the save is over. */
  blocks: () => ReturnType<typeof fromDoc>;
  /** Learns what the same words became when they were saved. The caret stays. */
  adopt: (first: WrittenBlock[], saved: WrittenBlock[]) => void;
  /** The save is over, however it ended. */
  free: () => void;
  toFirstMark: () => void;
};

export default function DocumentEditor({
  handle,
  first,
  blocks,
  locked,
  onChange,
  onOpen,
  children,
}: {
  handle: RefObject<EditorHandle | null>;
  /** What legalAI wrote. Words that come back get their marks and sources from it. */
  first: WrittenBlock[];
  /** What the editor starts with. For another version, give it another key. */
  blocks: WrittenBlock[];
  locked: boolean;
  onChange: () => void;
  /** How many places still need the lawyer, as they type. */
  onOpen: (n: number) => void;
  /** What stands under the paragraph the caret is in. */
  children: (at: Standing, right: () => void) => ReactNode;
}) {
  const judge = useRef<Judge>(null as unknown as Judge);
  judge.current ??= standings(first, blocks);
  const held = useRef(locked);
  const changed = useRef(onChange);
  const told = useRef(onOpen);
  useEffect(() => {
    changed.current = onChange;
    told.current = onOpen;
  });
  const extensions = useMemo(() => [kit, Point, Identity, guard(judge, held)], []);
  const editor = useEditor({
    extensions,
    content: toDoc(blocks),
    injectCSS: false,
    editorProps: {
      attributes: { class: "doc", role: "textbox", "aria-multiline": "true", "aria-label": "The document" },
      transformPastedHTML: flatLists,
    },
    onUpdate: ({ transaction }) => {
      if (!transaction.getMeta("saved")) changed.current();
    },
  });
  useEffect(() => {
    held.current = locked;
    editor.setEditable(!locked, false);
  }, [editor, locked]);
  const now = useEditorState({
    editor,
    selector: ({ editor: e }) => {
      const each: Standing[] = [];
      e.state.doc.forEach((n) => void each.push(judged(judge.current, n)));
      return { at: each[e.state.selection.$from.index(0)] ?? each[0], open: each.filter(isOpen).length };
    },
  });
  useEffect(() => told.current(now.open), [now.open]);
  useImperativeHandle(
    handle,
    () => ({
      blocks: () => {
        held.current = true;
        return fromDoc(editor.getJSON());
      },
      adopt: (began, saved) => {
        judge.current = standings(began, saved);
        const { doc, tr } = editor.state;
        let i = 0;
        doc.forEach((_, at) => {
          const id = saved[i++]?.id;
          if (id) tr.setNodeAttribute(at, "blockId", id);
        });
        editor.view.dispatch(tr.setMeta("saved", true).setMeta("addToHistory", false));
      },
      free: () => {
        held.current = false;
      },
      toFirstMark: () => {
        let to: number | undefined;
        editor.state.doc.forEach((n, at) => {
          if (to === undefined && isOpen(judged(judge.current, n))) to = at + 1;
        });
        if (to !== undefined) editor.chain().setTextSelection(to).focus().scrollIntoView().run();
      },
    }),
    [editor],
  );
  return (
    <>
      <Tools editor={editor} locked={locked} />
      <EditorContent editor={editor} />
      {now.at &&
        children(now.at, () => {
          // Only the paragraph the caret is in: the strip shows no other.
          const { $from } = editor.state.selection;
          const words = rightAbout(wordsIn($from.node(1)));
          editor.view.dispatch(editor.state.tr.setNodeAttribute($from.before(1), "right", words));
          editor.commands.focus();
        })}
    </>
  );
}

const styles = {
  paragraph: "Text",
  h1: "Heading 1",
  h2: "Heading 2",
  h3: "Heading 3",
  bullet: "Bullets",
  numbered: "Numbers",
};
type Style = keyof typeof styles;

function Tools({ editor, locked }: { editor: Editor; locked: boolean }) {
  const now = useEditorState({
    editor,
    selector: ({ editor: e }) => {
      const at = e.state.selection.$from.parent;
      const style =
        at.type.name === "heading" ? `h${at.attrs.level}` : at.type.name === "point" ? at.attrs.kind : "paragraph";
      return {
        style: style as Style,
        bold: e.isActive("bold"),
        italic: e.isActive("italic"),
        underline: e.isActive("underline"),
        undo: e.can().undo(),
        redo: e.can().redo(),
      };
    },
  });
  const set = (to: Style) => {
    const c = editor.chain().focus();
    if (to === "paragraph") c.setNode("paragraph").run();
    else if (to === "bullet" || to === "numbered") c.setNode("point", { kind: to, level: 1 }).run();
    else c.setNode("heading", { level: Number(to[1]) }).run();
  };
  const button = (name: string, on: boolean | undefined, run: () => void, sign: ReactNode, off = false) => (
    <button
      type="button"
      aria-label={name}
      title={name}
      aria-pressed={on}
      disabled={off || locked}
      onMouseDown={(e) => e.preventDefault()} // the words stay selected
      onClick={run}
      className={`min-w-8 cursor-pointer rounded border px-2 py-1 text-[13px] text-ink disabled:cursor-default disabled:opacity-40 ${on ? "border-ink bg-side" : "border-line bg-page hover:bg-side"}`}
    >
      {sign}
    </button>
  );
  return (
    <div
      role="toolbar"
      aria-label="Formatting"
      className="sticky top-0 z-10 flex flex-wrap items-center gap-1 border-b border-line bg-page py-2"
    >
      <label className="mr-1">
        <span className="sr-only">Style</span>
        <select
          value={now.style}
          disabled={locked}
          onChange={(e) => set(e.target.value as Style)}
          className="rounded border border-line bg-page px-1.5 py-1 text-[13px] text-ink"
        >
          {(Object.keys(styles) as Style[]).map((s) => (
            <option key={s} value={s}>
              {styles[s]}
            </option>
          ))}
        </select>
      </label>
      {button("Bold", now.bold, () => editor.chain().focus().toggleBold().run(), <b>B</b>)}
      {button("Italic", now.italic, () => editor.chain().focus().toggleItalic().run(), <i>I</i>)}
      {button("Underline", now.underline, () => editor.chain().focus().toggleUnderline().run(), <u>U</u>)}
      {button("Undo", undefined, () => editor.chain().focus().undo().run(), "Undo", !now.undo)}
      {button("Redo", undefined, () => editor.chain().focus().redo().run(), "Redo", !now.redo)}
    </div>
  );
}
