// Wrapping the selection in a Markdown mark such as `**`.

import { type ChangeSpec, EditorSelection, type StateCommand } from "@codemirror/state";

/** What opens a line before its text: indent, quote marks, a list marker, a task box, a heading's marks. */
const linePrefix = /^(?:[ \t]*(?:>|[-+*](?=[ \t])|\d+[.)](?=[ \t])|\[[ xX]\](?=[ \t])|#{1,6}(?=[ \t]|$)))*[ \t]*/;

/**
 * Wraps the selection in a Markdown mark such as `**`, or unwraps it when the
 * mark is already on both sides. The mark goes around the text alone: a
 * selection that takes in a line's quote marks, list marker or heading marks
 * leaves them outside, and spaces at either end stay outside, where Markdown
 * would not read the mark. A selection over several lines wraps the text of
 * each line on its own, since a mark cannot reach across a new block.
 */
export function toggleWrap(wrap: string): StateCommand {
  const n = wrap.length;
  return ({ state, dispatch }) => {
    dispatch(
      state.update(
        state.changeByRange((range) => {
          if (range.empty) {
            const pos = range.from;
            if (state.sliceDoc(pos - n, pos) === wrap && state.sliceDoc(pos, pos + n) === wrap) {
              return { changes: { from: pos - n, to: pos + n }, range: EditorSelection.cursor(pos - n) };
            }
            return { changes: { from: pos, insert: wrap + wrap }, range: EditorSelection.cursor(pos + n) };
          }
          // The text of each line the selection covers, without its prefix or the spaces at its ends.
          const pieces: { from: number; to: number }[] = [];
          for (let pos = range.from; pos <= range.to; ) {
            const line = state.doc.lineAt(pos);
            const content = line.from + linePrefix.exec(line.text)![0].length;
            let from = Math.max(pos, content);
            let to = Math.min(range.to, line.to);
            while (from < to && /\s/.test(state.sliceDoc(from, from + 1))) from++;
            while (to > from && /\s/.test(state.sliceDoc(to - 1, to))) to--;
            if (to > from) pieces.push({ from, to });
            pos = line.to + 1;
          }
          if (!pieces.length) return { range };
          // Where the selection runs on to another line, the marks of an
          // earlier wrap sit inside it: a piece's text holds them.
          const inner = (p: { from: number; to: number }, i: number) => ({
            from: i > 0 && state.sliceDoc(p.from, p.from + n) === wrap ? p.from + n : p.from,
            to: i < pieces.length - 1 && state.sliceDoc(p.to - n, p.to) === wrap ? p.to - n : p.to,
          });
          const wrapped = pieces
            .map(inner)
            .every((p) => p.to >= p.from && state.sliceDoc(p.from - n, p.from) === wrap && state.sliceDoc(p.to, p.to + n) === wrap);
          const changes: ChangeSpec[] = [];
          for (const [i, piece] of pieces.entries()) {
            const p = wrapped ? inner(piece, i) : piece;
            if (wrapped) changes.push({ from: p.from - n, to: p.from }, { from: p.to, to: p.to + n });
            else changes.push({ from: p.from, insert: wrap }, { from: p.to, insert: wrap });
          }
          const set = state.changes(changes);
          // The selection keeps the text it held, marks outside it.
          const first = pieces[0];
          const last = pieces[pieces.length - 1];
          const from = set.mapPos(first.from, 1);
          const to = set.mapPos(last.to, -1);
          return { changes: set, range: range.anchor > range.head ? EditorSelection.range(to, from) : EditorSelection.range(from, to) };
        }),
        { userEvent: "input", scrollIntoView: true },
      ),
    );
    return true;
  };
}
