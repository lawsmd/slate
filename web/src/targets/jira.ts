// The Jira target: Markdown to Atlassian Document Format, the body of a Jira
// Cloud comment or description.

import { parser as baseParser, GFM } from "@lezer/markdown";
import type { SyntaxNode, Tree } from "@lezer/common";
import { calloutPanels, calloutPattern, DashRule, fileBeside, mentionScheme } from "../syntax";
import type { Loss, Source, Target } from "./index";
import { fromADF, lostOnImport } from "./jira-import";

const syntax = [GFM, DashRule];
const mdParser = baseParser.configure(syntax);

export interface Mark {
  type: string;
  attrs?: Record<string, unknown>;
}

export interface ADFNode {
  type: string;
  version?: number;
  attrs?: Record<string, unknown>;
  content?: ADFNode[];
  text?: string;
  marks?: Mark[];
}

const entities: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: " " };

// Block types Jira accepts inside each container.
const inListItem = new Set(["paragraph", "bulletList", "orderedList", "codeBlock", "taskList", "mediaSingle"]);
const inQuote = new Set(["paragraph", "bulletList", "orderedList", "codeBlock", "mediaSingle"]);
const inPanel = new Set(["paragraph", "heading", "bulletList", "orderedList", "codeBlock", "taskList", "rule", "mediaSingle"]);

/**
 * Converts Markdown, or a document already parsed with this target's syntax.
 * With `stores` set, an image with a relative path is a file the host sends
 * along: see `stored`.
 */
export function toADF(doc: string, tree: Tree = mdParser.parse(doc), stores = false): ADFNode {
  return new Converter(doc, tree, stores).document();
}

/**
 * The file an image names, when the export makes a media node of it. Jira
 * shows media as a block, so the image has to stand in a paragraph itself:
 * one in a heading, a table or emphasis is sent as a link.
 */
function stored(doc: string, n: SyntaxNode): string | null {
  if (n.name !== "Image" || n.parent?.name !== "Paragraph") return null;
  const url = n.getChild("URL");
  return url && fileBeside(doc.slice(url.from, url.to));
}

/** Constructs Jira has no form for, and what the export makes of each. */
const losses: Record<string, string> = {
  Image: "Jira takes no image from Markdown. It is sent as a link.",
  HTMLBlock: "Jira takes no HTML. It is sent as plain text.",
  HTMLTag: "Jira takes no HTML. It is sent as plain text.",
  Comment: "Jira takes no HTML comment. It is sent as plain text.",
  CommentBlock: "Jira takes no HTML comment. It is sent as plain text.",
  LinkReference: "Jira takes no link definition. It is sent as plain text.",
};

function unsupported(source: Source): Loss[] {
  const out: Loss[] = [];
  source.tree.iterate({
    enter(n) {
      const reason = losses[n.name];
      if (!reason || (source.stores && stored(source.text, n.node) !== null)) return;
      out.push({ from: n.from, to: n.to, reason });
      return false;
    },
  });
  return out;
}

export const jira: Target = {
  name: "jira",
  syntax,
  render: { code: "block", table: "block" },
  unsupported,
  export: (source) => ({
    mime: "application/json",
    body: JSON.stringify(toADF(source.text, source.tree, source.stores)),
  }),
  import: (body) => fromADF(body),
  importLoss: lostOnImport,
};

class Converter {
  private ids = 0;

  constructor(
    private readonly doc: string,
    private readonly tree: Tree,
    private readonly stores: boolean,
  ) {}

  document(): ADFNode {
    return { version: 1, type: "doc", content: this.blocks(this.tree.topNode) };
  }

  private slice(from: number, to: number): string {
    return this.doc.slice(from, to);
  }

  private nextId(): string {
    return `slate-${++this.ids}`;
  }

  private blocks(parent: SyntaxNode, skip?: Set<string>): ADFNode[] {
    const out: ADFNode[] = [];
    for (let n = parent.firstChild; n; n = n.nextSibling) {
      if (!skip?.has(n.name)) out.push(...this.block(n));
    }
    return out;
  }

  private block(n: SyntaxNode): ADFNode[] {
    const heading = /^(?:ATX|Setext)Heading(\d)$/.exec(n.name);
    if (heading) {
      return [{ type: "heading", attrs: { level: Number(heading[1]) }, content: trim(this.inline(n)) }];
    }
    switch (n.name) {
      case "Paragraph":
        return this.paragraphs(n, n.from, n.to);
      case "Blockquote":
        return [this.quote(n)];
      case "BulletList":
        return [this.list(n, false)];
      case "OrderedList":
        return [this.list(n, true)];
      case "FencedCode":
      case "CodeBlock":
        return [this.code(n)];
      case "HorizontalRule":
        return [{ type: "rule" }];
      case "Table":
        return [this.table(n)];
      case "QuoteMark":
      case "ListMark":
        return [];
      default:
        return [this.plain(n)];
    }
  }

  /**
   * A paragraph from one place in it to another, divided at each image the
   * host sends along. The media node's id is the image's path, and the host
   * puts the ID Jira gave the file in its place.
   */
  private paragraphs(n: SyntaxNode, from: number, to: number): ADFNode[] {
    const out: ADFNode[] = [];
    const add = (end: number) => {
      const content = trim(this.inline(n, [], from, end));
      if (content.length) out.push(paragraph(content));
    };
    for (let c = n.firstChild; c && this.stores; c = c.nextSibling) {
      const id = c.from < from || c.to > to ? null : stored(this.doc, c);
      if (id === null) continue;
      add(c.from);
      const attrs: Record<string, unknown> = { type: "file", id, collection: "" };
      const marks = c.getChildren("LinkMark");
      const alt = marks.length > 1 ? this.slice(marks[0].to, marks[1].from) : "";
      if (alt) attrs.alt = alt;
      out.push({ type: "mediaSingle", attrs: { layout: "center" }, content: [{ type: "media", attrs }] });
      from = c.to;
    }
    add(to);
    return out.length ? out : [paragraph([])];
  }

  /** A paragraph holding a node's source text, for blocks with no ADF form here. */
  private plain(n: SyntaxNode): ADFNode {
    const out: ADFNode[] = [];
    this.text(out, n.from, n.to, []);
    return paragraph(trim(out));
  }

  /** Replaces blocks the container does not accept with their source text. */
  private restrict(n: SyntaxNode, allowed: Set<string>, skip: Set<string>): ADFNode[] {
    const out: ADFNode[] = [];
    for (let c = n.firstChild; c; c = c.nextSibling) {
      if (skip.has(c.name)) continue;
      for (const b of this.block(c)) out.push(allowed.has(b.type) ? b : this.plain(c));
    }
    return out;
  }

  private quote(n: SyntaxNode): ADFNode {
    const first = n.getChild("Paragraph");
    if (first) {
      const firstLine = this.slice(first.from, first.to).split("\n", 1)[0];
      const m = calloutPattern.exec(firstLine);
      if (m) {
        const content: ADFNode[] = [];
        const title = m[2].trim();
        if (title) content.push(paragraph([{ type: "text", text: title, marks: [{ type: "strong" }] }]));
        const rest = Math.min(first.from + firstLine.length + 1, first.to);
        content.push(...this.paragraphs(first, rest, first.to).filter((b) => b.content));
        for (let c = first.nextSibling; c; c = c.nextSibling) {
          if (c.name === "QuoteMark") continue;
          for (const b of this.block(c)) content.push(inPanel.has(b.type) ? b : this.plain(c));
        }
        if (!content.length) content.push(paragraph([]));
        const panelType = calloutPanels[m[1].toLowerCase()] ?? "info";
        return { type: "panel", attrs: { panelType }, content };
      }
    }
    const content = this.restrict(n, inQuote, new Set(["QuoteMark"]));
    return { type: "blockquote", content: content.length ? content : [paragraph([])] };
  }

  private list(n: SyntaxNode, ordered: boolean): ADFNode {
    const items = n.getChildren("ListItem");
    if (!ordered && items.length > 0 && items.every((it) => it.getChild("Task"))) {
      return this.taskList(items);
    }
    const node: ADFNode = {
      type: ordered ? "orderedList" : "bulletList",
      content: items.map((it) => this.listItem(it)),
    };
    if (ordered && items.length) {
      const mark = items[0].getChild("ListMark");
      const start = mark ? parseInt(this.slice(mark.from, mark.to), 10) : 1;
      if (Number.isFinite(start) && start !== 1) node.attrs = { order: start };
    }
    return node;
  }

  private listItem(item: SyntaxNode): ADFNode {
    const content: ADFNode[] = [];
    for (let c = item.firstChild; c; c = c.nextSibling) {
      if (c.name === "ListMark" || c.name === "QuoteMark") continue;
      if (c.name === "Task") {
        // A task in a list that also has plain items keeps its marker as text.
        const marker = c.getChild("TaskMarker");
        const inline: ADFNode[] = [];
        if (marker) this.text(inline, marker.from, marker.to, []);
        this.inlineInto(inline, c, [], marker ? marker.to : c.from, c.to);
        content.push(paragraph(trim(inline)));
        continue;
      }
      for (const b of this.block(c)) content.push(inListItem.has(b.type) ? b : this.plain(c));
    }
    // Jira requires an item to open with a paragraph or a code block.
    if (!content.length || (content[0].type !== "paragraph" && content[0].type !== "codeBlock")) {
      content.unshift(paragraph([]));
    }
    return { type: "listItem", content };
  }

  private taskList(items: SyntaxNode[]): ADFNode {
    const content: ADFNode[] = [];
    for (const item of items) {
      const task = item.getChild("Task")!;
      const marker = task.getChild("TaskMarker");
      const done = marker ? /x/i.test(this.slice(marker.from, marker.to)) : false;
      const inline = trim(this.inline(task, [], marker ? marker.to : task.from, task.to));
      const nested: ADFNode[] = [];
      for (let c = task.nextSibling; c; c = c.nextSibling) {
        if (c.name === "ListMark" || c.name === "QuoteMark") continue;
        const blocks = this.block(c);
        if (blocks.length === 1 && blocks[0].type === "taskList") {
          nested.push(blocks[0]);
        } else {
          // A task item holds inline content only. Other blocks follow as text.
          inline.push({ type: "hardBreak" });
          this.text(inline, c.from, c.to, []);
        }
      }
      content.push({
        type: "taskItem",
        attrs: { localId: this.nextId(), state: done ? "DONE" : "TODO" },
        content: trim(inline),
      });
      content.push(...nested);
    }
    return { type: "taskList", attrs: { localId: this.nextId() }, content };
  }

  private code(n: SyntaxNode): ADFNode {
    const node: ADFNode = { type: "codeBlock" };
    const info = n.getChild("CodeInfo");
    const language = info ? this.slice(info.from, info.to).trim().split(/\s+/)[0] : "";
    if (language) node.attrs = { language };
    const parts = n.getChildren("CodeText");
    if (parts.length) {
      let text = this.slice(parts[0].from, parts[parts.length - 1].to);
      if (n.name === "CodeBlock") text = text.replace(/\n(?: {4}|\t)/g, "\n");
      // Inside a quote or list the continuation lines carry the container's prefix.
      const column = parts[0].from - this.doc.lastIndexOf("\n", parts[0].from - 1) - 1;
      if (column > 0 && n.name === "FencedCode") {
        const prefix = new RegExp(`\\n[ \\t>]{0,${column}}`, "g");
        text = text.replace(prefix, "\n");
      }
      if (text) node.content = [{ type: "text", text }];
    }
    return node;
  }

  private table(n: SyntaxNode): ADFNode {
    const rows: ADFNode[] = [];
    let columns = 0;
    for (let row = n.firstChild; row; row = row.nextSibling) {
      if (row.name !== "TableHeader" && row.name !== "TableRow") continue;
      const header = row.name === "TableHeader";
      const cells = this.cells(row);
      if (header) columns = cells.length;
      while (cells.length < columns) cells.push([]);
      if (columns) cells.length = columns;
      rows.push({
        type: "tableRow",
        content: cells.map((content) => ({
          type: header ? "tableHeader" : "tableCell",
          attrs: {},
          content: [paragraph(content)],
        })),
      });
    }
    return { type: "table", attrs: { isNumberColumnEnabled: false, layout: "default" }, content: rows };
  }

  /** The inline content of each cell in a table row, empty cells included. */
  private cells(row: SyntaxNode): ADFNode[][] {
    // The parser makes no node for an empty cell, so cells are found between
    // the delimiters.
    const bounds: [number, number][] = [];
    let start = row.from;
    for (let c = row.firstChild; c; c = c.nextSibling) {
      if (c.name !== "TableDelimiter") continue;
      bounds.push([start, c.from]);
      start = c.to;
    }
    bounds.push([start, row.to]);
    const blank = ([from, to]: [number, number]) => !this.slice(from, to).trim();
    if (bounds.length > 1 && blank(bounds[0])) bounds.shift();
    if (bounds.length > 1 && blank(bounds[bounds.length - 1])) bounds.pop();
    return bounds.map(([from, to]) => {
      for (let c = row.firstChild; c; c = c.nextSibling) {
        if (c.name === "TableCell" && c.from >= from && c.to <= to) return trim(this.inline(c));
      }
      return [];
    });
  }

  private inline(n: SyntaxNode, marks: Mark[] = [], from = n.from, to = n.to): ADFNode[] {
    const out: ADFNode[] = [];
    this.inlineInto(out, n, marks, from, to);
    return out;
  }

  private inlineInto(out: ADFNode[], n: SyntaxNode, marks: Mark[], from: number, to: number): void {
    let pos = from;
    for (let c = n.firstChild; c; c = c.nextSibling) {
      if (c.from < from || c.to > to) continue;
      this.text(out, pos, c.from, marks);
      this.inlineNode(out, c, marks);
      pos = c.to;
    }
    this.text(out, pos, to, marks);
  }

  private inlineNode(out: ADFNode[], n: SyntaxNode, marks: Mark[]): void {
    switch (n.name) {
      case "Emphasis":
        return this.inlineInto(out, n, withMark(marks, { type: "em" }), n.from, n.to);
      case "StrongEmphasis":
        return this.inlineInto(out, n, withMark(marks, { type: "strong" }), n.from, n.to);
      case "Strikethrough":
        return this.inlineInto(out, n, withMark(marks, { type: "strike" }), n.from, n.to);
      case "InlineCode": {
        const codeMarks = n.getChildren("CodeMark");
        if (codeMarks.length < 2) return pushText(out, this.slice(n.from, n.to), marks);
        let code = this.slice(codeMarks[0].to, codeMarks[codeMarks.length - 1].from).replace(/\n/g, " ");
        if (code.length > 2 && code.startsWith(" ") && code.endsWith(" ") && code.trim()) code = code.slice(1, -1);
        // Jira allows the code mark together with a link and nothing else.
        const link = marks.filter((m) => m.type === "link");
        return pushText(out, code, [{ type: "code" }, ...link]);
      }
      case "Link":
        return this.link(out, n, marks);
      case "Image": {
        const url = n.getChild("URL");
        const linkMarks = n.getChildren("LinkMark");
        if (!url || linkMarks.length < 2) return pushText(out, this.slice(n.from, n.to), marks);
        const href = this.slice(url.from, url.to);
        const alt = this.slice(linkMarks[0].to, linkMarks[1].from) || href;
        return pushText(out, alt, withMark(marks, { type: "link", attrs: { href } }));
      }
      case "Autolink": {
        const url = n.getChild("URL");
        const href = url ? this.slice(url.from, url.to) : this.slice(n.from + 1, n.to - 1);
        return pushText(out, href, withMark(marks, { type: "link", attrs: { href: absolute(href) } }));
      }
      case "URL": {
        const href = this.slice(n.from, n.to);
        return pushText(out, href, withMark(marks, { type: "link", attrs: { href: absolute(href) } }));
      }
      case "HardBreak":
        if (out.length && out[out.length - 1].type !== "hardBreak") out.push({ type: "hardBreak" });
        return;
      case "Escape":
        return pushText(out, this.slice(n.from + 1, n.to), marks);
      case "Entity": {
        const raw = this.slice(n.from, n.to);
        const name = raw.slice(1, -1);
        let decoded = entities[name];
        if (decoded === undefined && name.startsWith("#")) {
          const code = /^#x/i.test(name) ? parseInt(name.slice(2), 16) : parseInt(name.slice(1), 10);
          if (Number.isFinite(code) && code > 0 && code <= 0x10ffff) decoded = String.fromCodePoint(code);
        }
        return pushText(out, decoded ?? raw, marks);
      }
      case "QuoteMark":
      case "ListMark":
      case "HeaderMark":
      case "TaskMarker":
      case "EmphasisMark":
      case "StrikethroughMark":
      case "CodeMark":
      case "LinkMark":
      case "TableDelimiter":
        return;
      default:
        return this.text(out, n.from, n.to, marks);
    }
  }

  private link(out: ADFNode[], n: SyntaxNode, marks: Mark[]): void {
    const url = n.getChild("URL");
    const linkMarks = n.getChildren("LinkMark");
    if (!url || linkMarks.length < 2) {
      // A reference link or a bare [bracket]: keep the text as written.
      this.text(out, n.from, n.to, marks);
      return;
    }
    const href = this.slice(url.from, url.to);
    const from = linkMarks[0].to;
    const to = linkMarks[1].from;
    if (href.startsWith(mentionScheme)) {
      let id = href.slice(mentionScheme.length);
      try {
        id = decodeURIComponent(id);
      } catch {
        // keep the raw text
      }
      const label = this.slice(from, to);
      out.push({ type: "mention", attrs: { id, text: label.startsWith("@") ? label : "@" + label } });
      return;
    }
    this.inlineInto(out, n, withMark(marks, { type: "link", attrs: { href } }), from, to);
  }

  /**
   * Appends source text. A line break inside a paragraph becomes a hard
   * break, because the editor shows it as a new line.
   */
  private text(out: ADFNode[], from: number, to: number, marks: Mark[]): void {
    if (to <= from) return;
    const lines = this.slice(from, to).split("\n");
    lines.forEach((line, i) => {
      if (i > 0 && out.length && out[out.length - 1].type !== "hardBreak") out.push({ type: "hardBreak" });
      if (i < lines.length - 1) line = line.trimEnd();
      pushText(out, line, marks);
    });
  }
}

function paragraph(content: ADFNode[]): ADFNode {
  return content.length ? { type: "paragraph", content } : { type: "paragraph" };
}

function absolute(href: string): string {
  if (/^[a-z][\w+.-]*:/i.test(href)) return href;
  if (/^[^\s@/]+@[^\s@/]+$/.test(href)) return "mailto:" + href;
  return "http://" + href;
}

function withMark(marks: Mark[], mark: Mark): Mark[] {
  return marks.some((m) => m.type === mark.type) ? marks : [...marks, mark];
}

function sameMarks(a: Mark[] | undefined, b: Mark[]): boolean {
  return JSON.stringify(a ?? []) === JSON.stringify(b);
}

function pushText(out: ADFNode[], text: string, marks: Mark[]): void {
  const last = out[out.length - 1];
  // Text at the start of a line loses its indentation and any space left
  // behind by a container prefix such as "> ".
  if (!last || last.type === "hardBreak") text = text.trimStart();
  if (!text) return;
  if (last && last.type === "text" && sameMarks(last.marks, marks)) {
    last.text += text;
    return;
  }
  const node: ADFNode = { type: "text", text };
  if (marks.length) node.marks = marks;
  out.push(node);
}

/** Removes hard breaks and white space from both ends of inline content. */
function trim(nodes: ADFNode[]): ADFNode[] {
  while (nodes.length && nodes[nodes.length - 1].type === "hardBreak") nodes.pop();
  while (nodes.length && nodes[0].type === "hardBreak") nodes.shift();
  const last = nodes[nodes.length - 1];
  if (last?.type === "text") {
    last.text = last.text!.trimEnd();
    if (!last.text) {
      nodes.pop();
      return trim(nodes);
    }
  }
  return nodes;
}
