// Following a link. When the host asks for it, a click on a link, or
// alt+enter with the cursor in one, tells the host which link it was. The
// editor opens nothing itself. `anchorPos` finds the place a link names in
// the document, for `slate.reveal`.

import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import type { EditorState } from "@codemirror/state";
import { EditorView, keymap } from "@codemirror/view";
import type { SyntaxNode } from "@lezer/common";
import { notifyHost } from "./host";
import { mentionScheme } from "./syntax";

/** A link as the host is told of it. */
export interface Followed {
  /** A wiki link's text before the divider, such as `Note#Heading`, or another link's URL. */
  href: string;
  /** Whether it is a wiki link, whose `href` names a note. */
  wiki: boolean;
  /** Whether it is an embed or an image. */
  embed: boolean;
}

let following = false;

/** Turns following on or off. Off, a click on a link places the cursor. */
export function setFollow(on: boolean): void {
  following = on;
}

/** Whether the host follows links. */
export function follows(): boolean {
  return following;
}

/** The link that holds `pos`, looking to that side of it. */
export function linkAt(state: EditorState, pos: number, side: -1 | 1): Followed | null {
  const text = (n: { from: number; to: number }) => state.sliceDoc(n.from, n.to);
  for (let n: SyntaxNode | null = syntaxTree(state).resolveInner(pos, side); n; n = n.parent) {
    switch (n.name) {
      case "WikiLink":
      case "WikiEmbed": {
        const marks = n.getChildren("WikiMark");
        if (marks.length < 2) return null;
        return { href: state.sliceDoc(marks[0].to, marks[1].from).trim(), wiki: true, embed: n.name === "WikiEmbed" };
      }
      case "Link":
      case "Image": {
        const url = n.getChild("URL");
        if (!url || text(url).startsWith(mentionScheme)) return null;
        return { href: text(url), wiki: false, embed: n.name === "Image" };
      }
      case "URL":
        if (n.parent?.name === "Link" || n.parent?.name === "Image") break;
        return { href: text(n), wiki: false, embed: false };
    }
  }
  return null;
}

/**
 * The element matching `selector` that a mouse event is on. A terminal
 * reports a click as the middle of a cell, which may fall in the gap between
 * two lines of text, so a few pixels above and below count too.
 */
function under(event: MouseEvent, selector: string): HTMLElement | null {
  const direct = (event.target as Element | null)?.closest?.<HTMLElement>(selector);
  if (direct) return direct;
  for (const dy of [-4, 4]) {
    const el = document.elementFromPoint(event.clientX, event.clientY + dy)?.closest<HTMLElement>(selector);
    if (el) return el;
  }
  return null;
}

/** Tells the host to follow a link drawn outside the editable text, as in a table. */
export function followDrawn(event: MouseEvent): boolean {
  const link = following && event.button === 0 ? under(event, "[data-href]") : null;
  if (!link) return false;
  notifyHost("follow", { href: link.dataset.href, wiki: link.dataset.wiki === "1", embed: link.dataset.embed === "1" });
  return true;
}

const clicks = EditorView.domEventHandlers({
  mousedown(event, view) {
    if (!following || event.button !== 0 || event.shiftKey) return false;
    const el = under(event, ".sl-link");
    if (!el || !view.contentDOM.contains(el) || el.dataset.href !== undefined) return false;
    const link = linkAt(view.state, view.posAtDOM(el), 1);
    if (!link) return false;
    event.preventDefault();
    notifyHost("follow", { ...link });
    return true;
  },
});

const keys = keymap.of([
  {
    key: "Alt-Enter",
    run(view) {
      if (!following) return false;
      const head = view.state.selection.main.head;
      const link = linkAt(view.state, head, -1) ?? linkAt(view.state, head, 1);
      if (!link) return false;
      notifyHost("follow", { ...link });
      return true;
    },
  },
]);

export const follow = [clicks, keys];

/** A heading's text or a link's anchor, reduced to what Obsidian compares. */
function plain(s: string): string {
  return s
    .replace(/[[\]|#^:%\\*_`~]/g, " ")
    .replace(/\s+/g, " ")
    .trim()
    .toLowerCase();
}

/**
 * Where the place a link names starts: a heading by its text, or with `^id`
 * the line that ends in that block name. -1 when the document has neither.
 */
export function anchorPos(state: EditorState, anchor: string): number {
  const doc = state.doc;
  const want = anchor.split("#").pop()!.trim();
  if (want.startsWith("^")) {
    for (let n = 1; n <= doc.lines; n++) {
      const line = doc.line(n);
      if (line.text === want || line.text.endsWith(" " + want)) return line.from;
    }
    return -1;
  }
  const key = plain(want);
  if (!key) return -1;
  let at = -1;
  (ensureSyntaxTree(state, doc.length, 1000) ?? syntaxTree(state)).iterate({
    enter(ref) {
      if (at >= 0) return false;
      if (!/^(ATX|Setext)Heading\d$/.test(ref.name)) return;
      const first = doc.lineAt(ref.from);
      const text = ref.name.startsWith("ATX")
        ? first.text.replace(/^\s*#+/, "").replace(/\s#+\s*$/, "")
        : doc.sliceString(ref.from, ref.to).replace(/\n[ \t]*[=-]+[ \t]*$/, "");
      if (plain(text) === key) at = first.from;
      return false;
    },
  });
  return at;
}
