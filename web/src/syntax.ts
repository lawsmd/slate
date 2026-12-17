// Conventions slate reads on top of Markdown. The live view draws them and
// the targets export them.

import type { SyntaxNode, Tree } from "@lezer/common";
import type { MarkdownConfig } from "@lezer/markdown";

/**
 * The file an image names by a path relative to the document, with the
 * escapes of a URL undone. Null for an address with a scheme or a host.
 */
export function fileBeside(href: string): string | null {
  href = href.replace(/^<|>$/g, "");
  if (!href || /^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith("//")) return null;
  try {
    return decodeURIComponent(href);
  } catch {
    return href;
  }
}

const frontmatterOpen = /^---[ \t]*$/;
const frontmatterClose = /^(---|\.\.\.)[ \t]*$/;

/**
 * Front matter: the YAML block that opens a note, between a `---` line at
 * the very start of the document and the next `---` or `...` line. CommonMark
 * would read it as a rule and a heading. It is one node, and nothing inside
 * it is read as Markdown.
 *
 * A `---` line with an empty line after it is a rule. A block with no closing
 * line runs to the end of the document, as an open code fence does.
 */
export const Frontmatter: MarkdownConfig = {
  defineNodes: [{ name: "Frontmatter", block: true }],
  parseBlock: [
    {
      name: "Frontmatter",
      before: "HorizontalRule",
      parse(cx, line) {
        if (cx.lineStart !== 0 || !frontmatterOpen.test(line.text) || !cx.peekLine().trim()) return false;
        let to = line.text.length;
        while (cx.nextLine()) {
          to = cx.lineStart + line.text.length;
          if (frontmatterClose.test(line.text)) {
            cx.nextLine();
            break;
          }
        }
        cx.addElement(cx.elt("Frontmatter", 0, to));
        return true;
      },
    },
  ],
};

/** Obsidian callout types and the kind each one is drawn and exported as. */
export const calloutPanels: Record<string, string> = {
  info: "info", todo: "info", abstract: "info", summary: "info", tldr: "info",
  question: "info", help: "info", faq: "info", example: "info",
  note: "note", quote: "note", cite: "note",
  tip: "success", hint: "success", important: "success", success: "success", check: "success", done: "success",
  warning: "warning", caution: "warning", attention: "warning",
  danger: "error", error: "error", bug: "error", failure: "error", fail: "error", missing: "error",
};

/** The first line of a callout: `[!type] title`. */
export const calloutPattern = /^\[!(\w+)\][+-]?[ \t]*(.*)$/;

/** The scheme of a mention link: `[@Name](mention:accountId)`. */
export const mentionScheme = "mention:";

/**
 * Obsidian's link to another note: `[[Note]]`, `[[Note|shown text]]`,
 * `[[Note#Heading]]`, `[[#Heading]]`, `[[Note#^block]]`. With `!` before it,
 * it is an embed: `![[picture.png]]`. In a table the divider is written `\|`.
 *
 * A `WikiLink` or `WikiEmbed` node holds a `WikiMark` for each bracket pair
 * and for the divider, and whichever it has of `WikiTarget`, `WikiAnchor`
 * (from the `#` on) and `WikiAlias`.
 */
export const WikiLink: MarkdownConfig = {
  defineNodes: ["WikiLink", "WikiEmbed", "WikiMark", "WikiTarget", "WikiAnchor", "WikiAlias"],
  parseInline: [
    {
      name: "WikiLink",
      before: "Link",
      parse(cx, next, pos) {
        const embed = next === 33; // !
        const open = embed ? pos + 1 : pos;
        if ((!embed && next !== 91) || cx.char(open) !== 91 || cx.char(open + 1) !== 91) return -1;
        const from = open + 2;
        const body = /^([^[\]\n]+)\]\]/.exec(cx.slice(from, cx.end))?.[1];
        if (body === undefined) return -1;
        const bar = body.indexOf("|");
        const divider = bar > 0 && body[bar - 1] === "\\" ? bar - 1 : bar;
        const left = bar < 0 ? body : body.slice(0, divider);
        const hash = left.indexOf("#");
        const target = hash < 0 ? left : left.slice(0, hash);
        if (!left.trim()) return -1;
        const kids = [cx.elt("WikiMark", pos, from)];
        if (target) kids.push(cx.elt("WikiTarget", from, from + target.length));
        if (hash >= 0) kids.push(cx.elt("WikiAnchor", from + hash, from + left.length));
        if (bar >= 0) {
          kids.push(cx.elt("WikiMark", from + divider, from + bar + 1));
          if (bar + 1 < body.length) kids.push(cx.elt("WikiAlias", from + bar + 1, from + body.length));
        }
        const end = from + body.length + 2;
        kids.push(cx.elt("WikiMark", end - 2, end));
        return cx.addElement(cx.elt(embed ? "WikiEmbed" : "WikiLink", pos, end, kids));
      },
    },
  ],
};

/** What a wiki link names: the note or file, and the place in it. */
export interface WikiParts {
  /** The note or file, as typed and trimmed. Empty for a link into the same note. */
  target: string;
  /** The heading or `^block` after the `#`, without the `#`. Empty for none. */
  anchor: string;
}

/** Splits the text of a wiki link before its divider: `Note#Heading`. */
export function wikiParts(href: string): WikiParts {
  const hash = href.indexOf("#");
  if (hash < 0) return { target: href.trim(), anchor: "" };
  return { target: href.slice(0, hash).trim(), anchor: href.slice(hash + 1).trim() };
}

/**
 * Obsidian's tag: `#tag` or `#tag/sub` at the start of a word. A tag of
 * digits alone is not one.
 */
export const Tag: MarkdownConfig = {
  defineNodes: ["Tag"],
  parseInline: [
    {
      name: "Tag",
      parse(cx, next, pos) {
        if (next !== 35) return -1; // #
        if (pos > cx.offset && !/\s/.test(cx.slice(pos - 1, pos))) return -1;
        const tag = /^#[\p{L}\p{N}_/-]+/u.exec(cx.slice(pos, Math.min(cx.end, pos + 200)))?.[0];
        if (!tag || !/[^\d#]/.test(tag)) return -1;
        return cx.addElement(cx.elt("Tag", pos, pos + tag.length));
      },
    },
  ],
};

/** Obsidian's name for a block, which a link reaches as `[[Note#^id]]`: ` ^id` at the end of a line. */
export const BlockId: MarkdownConfig = {
  defineNodes: ["BlockId"],
  parseInline: [
    {
      name: "BlockId",
      parse(cx, next, pos) {
        if (next !== 94) return -1; // ^
        if (pos > cx.offset && cx.slice(pos - 1, pos) !== " ") return -1;
        const id = /^\^[A-Za-z0-9-]+(?=\n|$)/.exec(cx.slice(pos, cx.end))?.[0];
        if (!id) return -1;
        return cx.addElement(cx.elt("BlockId", pos, pos + id.length));
      },
    },
  ],
};

/**
 * A line of dashes is a rule, also straight under a line of text. CommonMark
 * would make that text a heading, so deleting the empty line above a rule
 * would turn the paragraph above into a heading. A line of `=` under text is
 * still a heading.
 *
 * Other Markdown readers still make such text a heading: `ruleBreaks` puts
 * an empty line above each of these rules in an export.
 */
export const DashRule: MarkdownConfig = {
  parseBlock: [
    {
      name: "SetextHeading",
      leaf: () => ({
        nextLine(cx, line, leaf) {
          // A lazy line, one that leaves out a quote's marks, cannot underline. `depth`
          // counts the blocks the line continues; lezer does not declare it.
          const depth = (line as unknown as { depth: number }).depth;
          if (line.next !== 61 || depth < cx.depth || line.indent >= line.baseIndent + 4) return false; // =
          let end = line.pos + 1;
          while (end < line.text.length && line.text.charCodeAt(end) === 61) end++;
          if (line.text.slice(end).trim()) return false;
          const underline = cx.elt("HeaderMark", cx.lineStart + line.pos, cx.lineStart + end);
          cx.nextLine();
          cx.addLeafElement(
            leaf,
            cx.elt("SetextHeading1", leaf.start, cx.prevLineEnd(), [...cx.parser.parseInline(leaf.content, leaf.start), underline]),
          );
          return true;
        },
        finish: () => false,
      }),
    },
  ],
};

/**
 * The text with an empty line above each rule of dashes that sits straight
 * under a paragraph, so that other Markdown readers draw a rule there too.
 * Inside a quote the empty line keeps the quote marks.
 */
export function ruleBreaks(source: { text: string; tree: Tree }): string {
  const { text, tree } = source;
  const at: { pos: number; prefix: string }[] = [];
  tree.iterate({
    enter(node) {
      if (node.name !== "HorizontalRule") return;
      if (text[node.from] !== "-") return false;
      const start = text.lastIndexOf("\n", node.from - 1) + 1;
      if (start === 0) return false;
      const prevStart = text.lastIndexOf("\n", start - 2) + 1;
      const before = tree.resolveInner(start - 1, -1);
      let para = false;
      for (let n: SyntaxNode | null = before; n; n = n.parent) if (n.name === "Paragraph") para = true;
      if (!para || !text.slice(prevStart, start - 1).trim()) return false;
      at.push({ pos: start, prefix: text.slice(start, node.from).trimEnd() });
      return false;
    },
  });
  let out = text;
  for (const { pos, prefix } of at.reverse()) out = out.slice(0, pos) + prefix + "\n" + out.slice(pos);
  return out;
}
