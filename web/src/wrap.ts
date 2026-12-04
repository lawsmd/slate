// Wrapping the selection in a Markdown mark such as `**`.

import { type ChangeSpec, EditorSelection, type EditorState, type SelectionRange, type StateCommand } from "@codemirror/state";

/** What opens a line before its text: indent, quote marks, a list marker, a task box, a heading's marks. */
const linePrefix = /^(?:[ \t]*(?:>|[-+*](?=[ \t])|\d+[.)](?=[ \t])|\[[ xX]\](?=[ \t])|#{1,6}(?=[ \t]|$)))*[ \t]*/;

/** A stretch of one line's text. Its line's text starts at `floor` and ends at `ceiling`. */
interface Piece {
  from: number;
  to: number;
  floor: number;
  ceiling: number;
}

/** The text of each line a selection covers, without the line's prefix or the spaces at its ends. */
function piecesOf(state: EditorState, range: SelectionRange): Piece[] {
  const pieces: Piece[] = [];
  for (let pos = range.from; pos <= range.to; ) {
    const line = state.doc.lineAt(pos);
    const content = line.from + linePrefix.exec(line.text)![0].length;
    let from = Math.max(pos, content);
    let to = Math.min(range.to, line.to);
    while (from < to && /\s/.test(state.sliceDoc(from, from + 1))) from++;
    while (to > from && /\s/.test(state.sliceDoc(to - 1, to))) to--;
    if (to > from) pieces.push({ from, to, floor: content, ceiling: line.to });
    pos = line.to + 1;
  }
  return pieces;
}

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
          const pieces = piecesOf(state, range);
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

/**
 * Turns bold (bit 2) or italic (bit 1) on or off for the selection, keeping
 * the other. The stars around a text, and any the selection takes in at its
 * ends, are one run: `*` italic, `**` bold, `***` both. As in toggleWrap the
 * stars go around the text of each line alone. Over several lines the mark
 * goes off when every line has it, and otherwise on for the lines without it.
 */
export function toggleEmphasis(bit: 1 | 2): StateCommand {
  return ({ state, dispatch }) => {
    /** Counts the stars from one end of a stretch: its start when step is 1, its end when step is -1. */
    const stars = (from: number, to: number, step: 1 | -1) => {
      let n = 0;
      for (let p = step === 1 ? from : to - 1; p >= from && p < to && state.sliceDoc(p, p + 1) === "*"; p += step) n++;
      return n;
    };
    dispatch(
      state.update(
        state.changeByRange((range) => {
          let pieces: Piece[];
          if (range.empty) {
            const line = state.doc.lineAt(range.from);
            const content = line.from + linePrefix.exec(line.text)![0].length;
            pieces = [{ from: range.from, to: range.from, floor: Math.min(content, range.from), ceiling: line.to }];
          } else {
            pieces = piecesOf(state, range);
          }
          if (!pieces.length) return { range };
          // Each piece's text without the stars the selection took in, and the marks it has now.
          const spans = pieces.map((p) => {
            const innerL = stars(p.from, p.to, 1);
            const innerR = Math.min(stars(p.from, p.to, -1), p.to - p.from - innerL);
            const has = Math.min(3, stars(p.floor, p.from, -1) + innerL, stars(p.to, p.ceiling, 1) + innerR);
            return { from: p.from + innerL, to: p.to - innerR, has };
          });
          const off = spans.every((s) => (s.has & bit) !== 0);
          const changes: ChangeSpec[] = [];
          // Where the text of the first span starts and that of the last one ends, after the change.
          let from = 0;
          let to = 0;
          let moved = 0;
          for (const [i, s] of spans.entries()) {
            const next = off ? s.has & ~bit : s.has | bit;
            changes.push(
              { from: s.from - s.has, to: s.from, insert: "*".repeat(next) },
              { from: s.to, to: s.to + s.has, insert: "*".repeat(next) },
            );
            if (i === 0) from = s.from + next - s.has;
            to = s.to + moved + next - s.has;
            moved += 2 * (next - s.has);
          }
          return {
            changes,
            range: range.anchor > range.head ? EditorSelection.range(to, from) : EditorSelection.range(from, to),
          };
        }),
        { userEvent: "input", scrollIntoView: true },
      ),
    );
    return true;
  };
}
