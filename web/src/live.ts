// Live preview: decorations that draw Markdown constructs in place.

import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import { EditorState, type Line, Range, StateField } from "@codemirror/state";
import { Decoration, DecorationSet, EditorView } from "@codemirror/view";
import type { SyntaxNode } from "@lezer/common";
import { calloutPanels, calloutPattern, mentionScheme } from "./syntax";
import { focusField, renderCompartment, renderConfig } from "./config";
import { linkTarget, missingChanged, missingLinks } from "./links";
import { measure } from "./measure";
import { pictureOf, picturesChanged, pictureURL, PictureWidget } from "./pictures";
import {
  AnchorWidget,
  BulletWidget,
  CalloutWidget,
  CheckboxWidget,
  LanguageWidget,
  MentionWidget,
  RuleWidget,
  TableWidget,
} from "./widgets";

const hidden = Decoration.replace({});
const bullet = Decoration.replace({ widget: new BulletWidget() });
const rule = Decoration.replace({ widget: new RuleWidget() });
const tab = Decoration.mark({ class: "sl-tab" });
const anchorMark = Decoration.replace({ widget: new AnchorWidget() });
const hangWidgets = { bullet: new BulletWidget(), check: new CheckboxWidget(false) };

/**
 * Puts text in a measuring line as a hanging line shows it: each tab in a box
 * of its own, and the first `wide` characters, the line's indent, widened.
 */
function fillText(el: HTMLElement, s: string, wide = 0): void {
  if (wide > 0) {
    const span = document.createElement("span");
    span.className = "sl-indent";
    fillText(span, s.slice(0, wide));
    el.append(span);
    s = s.slice(wide);
  }
  for (const part of s.split(/(\t)/)) {
    if (part !== "\t") {
      el.append(part);
      continue;
    }
    const box = document.createElement("span");
    box.className = "sl-tab";
    box.textContent = part;
    el.append(box);
  }
}

/** The alias of an embed that gives a picture's size: a width, or a width and a height. */
export const embedSize = /^\s*\d+(?:x\d+)?\s*$/;

function build(state: EditorState): DecorationSet {
  const cfg = state.facet(renderConfig);
  const focused = state.field(focusField);
  const doc = state.doc;
  const tree = ensureSyntaxTree(state, doc.length, 200) ?? syntaxTree(state);
  const ranges = state.selection.ranges;
  const missing = missingLinks(state);
  const out: Range<Decoration>[] = [];

  /** Whether a cursor or selection reaches into [from, to]. */
  const touches = (from: number, to: number) => focused && ranges.some((r) => r.from <= to && r.to >= from);
  const linesTouched = (from: number, to: number) => touches(doc.lineAt(from).from, doc.lineAt(to).to);
  const text = (n: { from: number; to: number }) => doc.sliceString(n.from, n.to);
  const hide = (from: number, to: number) => {
    if (to > from) out.push(hidden.range(from, to));
  };
  const mark = (from: number, to: number, cls: string) => {
    if (to > from) out.push(Decoration.mark({ class: cls }).range(from, to));
  };
  const line = (pos: number, cls: string, attributes?: Record<string, string>) => {
    out.push(Decoration.line({ class: cls, attributes }).range(doc.lineAt(pos).from));
  };
  const hideMarks = (node: SyntaxNode, name: string) => {
    for (const m of node.getChildren(name)) hide(m.from, m.to);
  };
  const inline = (node: SyntaxNode, cls: string, markName: string) => {
    if (cfg.emphasis === "raw") return;
    mark(node.from, node.to, cls);
    if (!touches(node.from, node.to)) hideMarks(node, markName);
  };

  // Hanging indents. A line of a list item, which starts with a marker or an indent,
  // wraps under its own text: the line is padded by the width of what it
  // shows before the text, and its first row is pulled back by as much.
  const hangs = new Map<number, { em: number; to: number }>();
  /** The spaces and tabs at `pos`. */
  const blanks = (pos: number) => /^[ \t]*/.exec(doc.sliceString(pos, doc.lineAt(pos).to))![0];
  /** What a line shows of its text before `to`. A quote mark is hidden unless the cursor is on the line. */
  const lead = (l: Line, to: number) => {
    const s = doc.sliceString(l.from, to);
    return cfg.quote === "raw" || touches(l.from, l.to) ? s : s.replace(/> ?/g, "");
  };
  /** How many characters of `before`, shown at the start of line `l`, are its indent. */
  const indentOf = (l: Line, before: string) => {
    const ws = /^[ \t]*/.exec(l.text)![0];
    return before.startsWith(ws) ? ws.length : 0;
  };
  /** Widens the indent of line `l`. See .sl-indent in style.css. */
  const indented = new Set<number>();
  const markIndent = (l: Line) => {
    const n = /^[ \t]*/.exec(l.text)![0].length;
    if (n > 0 && !indented.has(l.from)) {
      indented.add(l.from);
      mark(l.from, l.from + n, "sl-indent");
    }
  };
  /** Hangs line `l`, whose text starts at `to` after `before`, a widget and `after`. */
  const hang = (l: Line, to: number, before: string, widget: "" | keyof typeof hangWidgets = "", after = "") => {
    if (!before && !widget && !after) return;
    const wide = indentOf(l, before);
    markIndent(l);
    const em = measure(`${wide}\n${widget}\n${before}\n${after}`, (el) => {
      fillText(el, before, wide);
      if (widget) el.append(hangWidgets[widget].toDOM(undefined as never));
      fillText(el, after);
    });
    if (em > (hangs.get(l.from)?.em ?? 0)) hangs.set(l.from, { em, to });
  };

  tree.iterate({
    enter(ref) {
      const node = ref.node;
      const name = ref.name;

      const atx = /^ATXHeading(\d)$/.exec(name);
      if (atx) {
        if (cfg.heading === "raw") return;
        line(node.from, `sl-h sl-h${atx[1]}`);
        if (!linesTouched(node.from, node.to)) {
          const m = node.getChild("HeaderMark");
          if (m) {
            let end = m.to;
            while (end < node.to && /[ \t]/.test(doc.sliceString(end, end + 1))) end++;
            hide(m.from, end);
          }
        } else {
          for (const m of node.getChildren("HeaderMark")) mark(m.from, m.to, "sl-dim");
        }
        return;
      }
      const setext = /^SetextHeading(\d)$/.exec(name);
      if (setext) {
        if (cfg.heading === "raw") return;
        const underline = node.getChild("HeaderMark");
        const last = underline ? doc.lineAt(underline.from).number - 1 : doc.lineAt(node.to).number;
        for (let n = doc.lineAt(node.from).number; n <= last; n++) line(doc.line(n).from, `sl-h sl-h${setext[1]}`);
        if (underline) mark(underline.from, underline.to, "sl-dim");
        return;
      }

      switch (name) {
        case "Frontmatter": {
          // Always as typed: it is data, and a hidden character would change it unseen.
          const first = doc.lineAt(node.from).number;
          const last = doc.lineAt(node.to).number;
          for (let n = first; n <= last; n++) line(doc.line(n).from, "sl-frontmatter");
          return false;
        }
        case "Emphasis":
          return inline(node, "sl-em", "EmphasisMark");
        case "StrongEmphasis":
          return inline(node, "sl-strong", "EmphasisMark");
        case "Strikethrough":
          return inline(node, "sl-strike", "StrikethroughMark");
        case "InlineCode":
          return inline(node, "sl-icode", "CodeMark");

        case "Link": {
          const url = node.getChild("URL");
          const marks = node.getChildren("LinkMark");
          if (!url || marks.length < 2) return;
          const touched = touches(node.from, node.to);
          if (text(url).startsWith(mentionScheme)) {
            if (cfg.mention === "raw") return false;
            if (touched) {
              mark(node.from, node.to, "sl-dim");
            } else {
              const label = doc.sliceString(marks[0].to, marks[1].from);
              out.push(Decoration.replace({ widget: new MentionWidget(label) }).range(node.from, node.to));
            }
            return false;
          }
          if (cfg.link === "raw") return;
          mark(marks[0].to, marks[1].from, "sl-link");
          if (touched) {
            mark(marks[1].from, node.to, "sl-dim");
          } else {
            hide(marks[0].from, marks[0].to);
            hide(marks[1].from, node.to);
          }
          return;
        }
        case "Autolink":
          if (cfg.link !== "raw") mark(node.from, node.to, "sl-link");
          return false;
        case "Image": {
          // The picture of a file beside the document shows after the image.
          const picture = pictureOf(state, node.node);
          const url = picture && pictureURL(picture.name);
          if (url) out.push(Decoration.widget({ widget: new PictureWidget(url), side: 1 }).range(node.to));
          return;
        }
        case "URL":
          if (cfg.link !== "raw" && node.parent?.name !== "Link" && node.parent?.name !== "Image") {
            mark(node.from, node.to, "sl-link");
          }
          return;

        case "WikiLink":
        case "WikiEmbed": {
          if (cfg.wikilink === "raw") return false;
          const marks = node.getChildren("WikiMark");
          const anchor = node.getChild("WikiAnchor");
          // An embed's alias may be a picture's width, as in `![[map.png|300]]`.
          const second = node.getChild("WikiAlias");
          const sized = node.name === "WikiEmbed" && second !== null && embedSize.test(text(second));
          const alias = sized ? null : second;
          const open = marks[0];
          // What the link shows: its alias, or the note and the place in it.
          const shown = alias ?? { from: open.to, to: (anchor ?? node.getChild("WikiTarget"))!.to };
          const named = node.getChild("WikiTarget");
          const dead = named !== null && missing.has(linkTarget(text(named)));
          // A picture the host sent stands for its embed, and shows after
          // the embed while the cursor is in it.
          const picture = pictureOf(state, node.node);
          const url = picture && pictureURL(picture.name);
          if (picture && url) {
            const widget = new PictureWidget(url, picture.width, picture.height);
            if (!touches(node.from, node.to)) {
              out.push(Decoration.replace({ widget }).range(node.from, node.to));
              return false;
            }
            out.push(Decoration.widget({ widget, side: 1 }).range(node.to));
          }
          mark(shown.from, shown.to, dead ? "sl-link sl-unresolved" : "sl-link");
          if (touches(node.from, node.to)) {
            mark(node.from, shown.from, "sl-dim");
            mark(shown.to, node.to, "sl-dim");
            return false;
          }
          hide(node.from, shown.from);
          hide(shown.to, node.to);
          if (!alias && anchor) {
            // As Obsidian shows it: "Note > Heading", and a heading of the same note alone.
            for (let pos = anchor.from; pos < anchor.to; pos++) {
              if (doc.sliceString(pos, pos + 1) !== "#") continue;
              if (pos === shown.from) hide(pos, pos + 1);
              else out.push(anchorMark.range(pos, pos + 1));
            }
          }
          return false;
        }
        case "Tag":
          if (cfg.wikilink !== "raw") mark(node.from, node.to, "sl-tag");
          return false;
        case "BlockId":
          if (cfg.wikilink !== "raw") mark(node.from, node.to, "sl-blockid");
          return false;

        case "ListItem": {
          if (cfg.list === "raw") return;
          const m = node.getChild("ListMark");
          if (!m) return;
          const task = node.getChild("Task");
          const marker = task?.getChild("TaskMarker");
          const first = doc.lineAt(m.from);
          const before = lead(first, m.from);
          const end = marker && task ? marker.to : m.to;
          const after = blanks(end);
          const typed = () => hang(first, end + after.length, before + doc.sliceString(m.from, end) + after);
          if (task && marker) {
            const checked = /x/i.test(text(marker));
            if (touches(m.from, marker.to)) {
              mark(m.from, marker.to, "sl-dim");
              typed();
            } else {
              hide(m.from, marker.from);
              out.push(Decoration.replace({ widget: new CheckboxWidget(checked) }).range(marker.from, marker.to));
              hang(first, end + after.length, before, "check", after);
            }
            if (checked) mark(Math.min(marker.to + 1, task.to), task.to, "sl-task-done");
          } else if (node.parent?.name === "OrderedList") {
            mark(m.from, m.to, "sl-list-num");
            typed();
          } else if (touches(m.from, m.to)) {
            mark(m.from, m.to, "sl-dim");
            typed();
          } else {
            out.push(bullet.range(m.from, m.to));
            hang(first, end + after.length, before, "bullet", after);
          }
          return;
        }
        case "Paragraph":
        case "Task": {
          // The later lines of a list item's text hang by their own indent.
          if (cfg.list === "raw" || node.parent?.name !== "ListItem") return;
          const item = doc.lineAt(node.parent.from).number;
          const last = doc.lineAt(node.to).number;
          for (let n = doc.lineAt(node.from).number; n <= last; n++) {
            if (n === item) continue;
            const l = doc.line(n);
            const to = l.from + /^[ \t>]*/.exec(l.text)![0].length;
            hang(l, to, lead(l, to));
          }
          return;
        }

        case "Blockquote": {
          if (cfg.quote === "raw") return;
          if (node.parent?.name === "Blockquote") return;
          const first = doc.lineAt(node.from);
          const last = doc.lineAt(node.to);
          const para = node.getChild("Paragraph");
          let callout: RegExpExecArray | null = null;
          if (para && cfg.callout !== "raw") {
            callout = calloutPattern.exec(doc.sliceString(para.from, Math.min(para.to, doc.lineAt(para.from).to)));
          }
          const panel = callout ? calloutPanels[callout[1].toLowerCase()] ?? "info" : "";
          for (let n = first.number; n <= last.number; n++) {
            let cls = callout ? `sl-callout sl-callout-${panel}` : "sl-quote";
            if (n === first.number) cls += " sl-block-first";
            if (n === last.number) cls += " sl-block-last";
            line(doc.line(n).from, cls);
          }
          if (callout && para) {
            const tagEnd = para.from + callout[0].length - callout[2].length;
            mark(tagEnd, para.from + callout[0].length, "sl-callout-title");
            if (linesTouched(para.from, para.from)) {
              mark(para.from, tagEnd, "sl-dim");
            } else {
              const widget = new CalloutWidget(callout[1], callout[2].trim() !== "");
              out.push(Decoration.replace({ widget }).range(para.from, tagEnd));
            }
          }
          return;
        }
        case "QuoteMark": {
          if (cfg.quote === "raw") return;
          if (linesTouched(node.from, node.to)) {
            mark(node.from, node.to, "sl-dim");
          } else {
            const end = doc.sliceString(node.to, node.to + 1) === " " ? node.to + 1 : node.to;
            hide(node.from, end);
          }
          return;
        }

        case "HorizontalRule":
          if (cfg.rule === "raw") return;
          if (linesTouched(node.from, node.to)) mark(node.from, node.to, "sl-dim");
          else out.push(rule.range(node.from, node.to));
          return;

        case "FencedCode": {
          if (cfg.code === "raw") return false;
          const marks = node.getChildren("CodeMark");
          const info = node.getChild("CodeInfo");
          const open = doc.lineAt(node.from);
          const end = doc.lineAt(node.to);
          const closed = marks.length >= 2 && doc.lineAt(marks[marks.length - 1].from).number > open.number;
          const inside = touches(open.from, end.to);
          // In live style both fences show while the cursor is anywhere in
          // the block. In block style the fences of a closed block never
          // show (blocks.ts keeps the cursor off them); an open fence with
          // no closing one shows while the cursor is on it.
          const showOpen = cfg.code === "live" ? inside : !closed && touches(open.from, open.to);
          const showClose = cfg.code === "live" && inside;
          for (let n = open.number; n <= end.number; n++) {
            const l = doc.line(n);
            const isOpen = n === open.number;
            const isClose = closed && n === end.number;
            let cls = "sl-code";
            let attributes: Record<string, string> | undefined;
            if (isOpen) cls += showOpen ? " sl-code-open" : " sl-code-open sl-code-head";
            else if (isClose) cls += showClose ? " sl-code-close" : " sl-code-close sl-code-foot";
            else attributes = { "data-ln": String(n - open.number) };
            if (n === end.number && !closed) cls += " sl-code-close";
            line(l.from, cls, attributes);
            if (isOpen && !showOpen && l.to > l.from) {
              const widget = new LanguageWidget(info ? text(info).trim() : "");
              out.push(Decoration.replace({ widget }).range(l.from, l.to));
            }
            if (isClose && !showClose) hide(l.from, l.to);
          }
          return false;
        }
        case "CodeBlock": {
          if (cfg.code === "raw") return false;
          const first = doc.lineAt(node.from).number;
          const last = doc.lineAt(node.to).number;
          for (let n = first; n <= last; n++) {
            let cls = "sl-code sl-code-plain";
            if (n === first) cls += " sl-code-open";
            if (n === last) cls += " sl-code-close";
            line(doc.line(n).from, cls);
          }
          return false;
        }

        case "Table": {
          if (cfg.table === "raw") return false;
          const first = doc.lineAt(node.from);
          const last = doc.lineAt(node.to);
          if (node.parent?.name === "Document" && !touches(first.from, last.to)) {
            let wiki = false;
            if (cfg.wikilink !== "raw") {
              tree.iterate({ from: node.from, to: node.to, enter: (n) => void (wiki ||= /^Wiki(Link|Embed)$/.test(n.name)) });
            }
            const source = doc.sliceString(first.from, last.to);
            const dead = wiki ? [...missing].filter((target) => source.includes(target)) : [];
            const widget = new TableWidget(source, wiki, dead);
            out.push(Decoration.replace({ widget, block: true }).range(first.from, last.to));
          } else {
            for (let n = first.number; n <= last.number; n++) line(doc.line(n).from, "sl-table-raw");
          }
          return false;
        }
      }
      return;
    },
  });

  for (const [from, { em, to }] of hangs) {
    out.push(Decoration.line({ class: "sl-hang", attributes: { style: `--sl-hang:${em.toFixed(3)}em` } }).range(from));
    // A tab's width depends on where it starts, and the first row starts left of the tab stops.
    for (let pos = from; pos < to; pos++) {
      if (doc.sliceString(pos, pos + 1) === "\t") out.push(tab.range(pos, pos + 1));
    }
  }
  return Decoration.set(out, true);
}

/** The decorations for the current document, selection and settings. */
export const liveField = StateField.define<DecorationSet>({
  create: build,
  update(value, tr) {
    const changed =
      tr.docChanged ||
      tr.selection !== undefined ||
      tr.reconfigured ||
      missingChanged(tr) ||
      picturesChanged(tr) ||
      tr.startState.field(focusField) !== tr.state.field(focusField) ||
      syntaxTree(tr.startState) !== syntaxTree(tr.state);
    return changed ? build(tr.state) : value;
  },
  provide: (field) => EditorView.decorations.from(field),
});

export { renderCompartment };
