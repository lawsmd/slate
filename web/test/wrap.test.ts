import { describe, expect, test } from "vitest";
import { EditorSelection, EditorState } from "@codemirror/state";
import { toggleWrap } from "../src/wrap";

/** Runs the wrap on text with "«" and "»" around the selection, or "|" at the cursor, and shows the result so. */
function wrap(mark: string, text: string): string {
  const anchor = text.includes("«") ? text.indexOf("«") : text.indexOf("|");
  const head = text.includes("»") ? text.indexOf("»") - 1 : anchor;
  let state = EditorState.create({
    doc: text.replace(/[|«»]/g, ""),
    selection: EditorSelection.single(anchor, head),
    extensions: EditorState.allowMultipleSelections.of(true),
  });
  toggleWrap(mark)({ state, dispatch: (tr) => (state = tr.state) });
  const { from, to } = state.selection.main;
  const doc = state.doc.toString();
  if (from === to) return doc.slice(0, from) + "|" + doc.slice(from);
  return doc.slice(0, from) + "«" + doc.slice(from, to) + "»" + doc.slice(to);
}

describe("wrapping the selection", () => {
  test("wraps and unwraps a selection", () => {
    expect(wrap("**", "a «b» c")).toBe("a **«b»** c");
    expect(wrap("**", "a **«b»** c")).toBe("a «b» c");
  });

  test("leaves spaces at the ends of the selection outside the mark", () => {
    expect(wrap("*", "«some words »and more")).toBe("*«some words»* and more");
    expect(wrap("*", "a« b »c")).toBe("a *«b»* c");
  });

  test("leaves a quote's marks outside the mark", () => {
    expect(wrap("*", "«> quoted text»")).toBe("> *«quoted text»*");
    expect(wrap("**", "«> > deep»")).toBe("> > **«deep»**");
  });

  test("leaves list markers, task boxes and heading marks outside the mark", () => {
    expect(wrap("**", "«- item»")).toBe("- **«item»**");
    expect(wrap("**", "«> 1. item»")).toBe("> 1. **«item»**");
    expect(wrap("*", "«- [ ] task»")).toBe("- [ ] *«task»*");
    expect(wrap("*", "«## Title»")).toBe("## *«Title»*");
  });

  test("wraps the text of each line on its own", () => {
    expect(wrap("*", "«> one\n> two»")).toBe("> *«one*\n> *two»*");
    expect(wrap("*", "«> one\n> two»").replace(/[«»]/g, "")).toBe("> *one*\n> *two*");
    expect(wrap("*", "> *«one*\n> *two»*")).toBe("> «one\n> two»");
  });

  test("a whole line selected with its line break wraps that line alone", () => {
    expect(wrap("**", "«> quoted\n»next")).toBe("> **«quoted»**\nnext");
  });

  test("a cursor gets an empty pair, and loses one", () => {
    expect(wrap("**", "a|b")).toBe("a**|**b");
    expect(wrap("**", "a**|**b")).toBe("a|b");
  });

  test("a selection of blanks alone changes nothing", () => {
    expect(wrap("*", "a«  »b")).toBe("a«  »b");
  });
});
