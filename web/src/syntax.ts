// Conventions slate reads on top of Markdown. The live view draws them and
// the targets export them.

import type { MarkdownConfig } from "@lezer/markdown";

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
