// Where a pasted image goes in the text.

import type { EditorState, TransactionSpec } from "@codemirror/state";

/** What may stand before an image that has its line to itself: indentation, quote marks and a list marker. */
const lineStart = /^[\s>]*(?:(?:[-*+]|\d+[.)])\s+)?$/;

/**
 * The change that puts an image on a line of its own in place of the
 * selection, with the cursor on the line after it. The text before and after
 * the selection moves to lines of its own. `wiki` writes the image as an
 * Obsidian embed.
 */
export function imagePaste(state: EditorState, name: string, wiki = false): TransactionSpec {
  const { from, to } = state.selection.main;
  const before = state.sliceDoc(state.doc.lineAt(from).from, from);
  const path = encodeURI(name).replace(/[()#?]/g, (c) => "%" + c.charCodeAt(0).toString(16));
  const insert = (lineStart.test(before) ? "" : "\n") + (wiki ? `![[${name}]]` : `![](${path})`) + "\n";
  return { changes: { from, to, insert }, selection: { anchor: from + insert.length } };
}
