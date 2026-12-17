// A target is a place the document goes after it is written: a Jira comment,
// an Obsidian note, a Markdown file, a text file. It owns the syntax the editor accepts,
// how that syntax is drawn while writing, and the export.
//
// The editor parses with the target's `syntax`, and `parse` here builds the
// same parser for export. What is exported is what was shown.
//
// To add a target, write one file that exports a Target and add it to
// `targets` below.

import { Tree } from "@lezer/common";
import { parser as commonmark, type MarkdownExtension } from "@lezer/markdown";
import type { RenderConfig } from "../config";
import { jira } from "./jira";
import { markdown } from "./markdown";
import { obsidian } from "./obsidian";
import { text } from "./text";

/** A document and its syntax tree, parsed with a target's syntax. */
export interface Source {
  text: string;
  tree: Tree;
  /** The host keeps the images the document names by a relative path, and sends them along. */
  stores?: boolean;
}

/** A document in the form its destination takes. */
export interface Exported {
  /** The media type of `body`. */
  mime: string;
  body: string;
}

/** A stretch of the document the target cannot carry as written. */
export interface Loss {
  from: number;
  to: number;
  /** What happens to it on export, shown to the writer. */
  reason: string;
}

export interface Target {
  name: string;
  /**
   * The document is plain text. The editor reads none of it as Markdown,
   * draws it as typed and gives it an empty syntax tree.
   */
  plain?: boolean;
  /** Markdown extensions beyond CommonMark. The editor and the export both parse with them. */
  syntax: MarkdownExtension[];
  /** Styles for the live view. Missing keys keep the editor's defaults. */
  render?: Partial<RenderConfig>;
  /** Finds what the export changes or drops. The editor marks each stretch. */
  unsupported?(source: Source): Loss[];
  export(source: Source): Exported;
  /** Turns the destination's form back into Markdown, where the target can. */
  import?(body: string): string;
  /** Names what `import` leaves out of a document, such as "media". */
  importLoss?(body: string): string[];
}

export const targets: Record<string, Target> = { markdown, jira, text, obsidian };

export const defaultTarget = "markdown";

/** Returns the target of that name. Throws for a name no target has. */
export function target(name: string): Target {
  const t = targets[name];
  if (!t) throw new Error(`no target named "${name}"; there are: ${Object.keys(targets).join(", ")}`);
  return t;
}

/** Parses text the way the editor does while it shows that target. */
export function parse(t: Target, text: string, stores = false): Source {
  if (t.plain) return { text, tree: Tree.empty, stores };
  return { text, tree: commonmark.configure(t.syntax).parse(text), stores };
}
