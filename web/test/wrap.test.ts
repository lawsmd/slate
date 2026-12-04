import { describe, expect, test } from "vitest";
import { EditorSelection, EditorState, type StateCommand } from "@codemirror/state";
import { toggleEmphasis, toggleWrap } from "../src/wrap";

/** Runs a command on text with "«" and "»" around the selection, or "|" at the cursor, and shows the result so. */
function run(cmd: StateCommand, text: string): string {
  const anchor = text.includes("«") ? text.indexOf("«") : text.indexOf("|");
  const head = text.includes("»") ? text.indexOf("»") - 1 : anchor;
  let state = EditorState.create({
    doc: text.replace(/[|«»]/g, ""),
    selection: EditorSelection.single(anchor, head),
    extensions: EditorState.allowMultipleSelections.of(true),
  });
  cmd({ state, dispatch: (tr) => (state = tr.state) });
  const { from, to } = state.selection.main;
  const doc = state.doc.toString();
  if (from === to) return doc.slice(0, from) + "|" + doc.slice(from);
  return doc.slice(0, from) + "«" + doc.slice(from, to) + "»" + doc.slice(to);
}

const wrap = (mark: string, text: string) => run(toggleWrap(mark), text);
const bold = (text: string) => run(toggleEmphasis(2), text);
const italic = (text: string) => run(toggleEmphasis(1), text);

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

describe("bold and italic", () => {
  test("each turns its own mark on and off", () => {
    expect(bold("a «b» c")).toBe("a **«b»** c");
    expect(bold("a **«b»** c")).toBe("a «b» c");
    expect(italic("a «b» c")).toBe("a *«b»* c");
    expect(italic("a *«b»* c")).toBe("a «b» c");
  });

  test("the two combine, and each keeps the other", () => {
    expect(italic("**«one two»**")).toBe("***«one two»***");
    expect(bold("***«one two»***")).toBe("*«one two»*");
    expect(bold("*«one two»*")).toBe("***«one two»***");
    expect(italic("***«one two»***")).toBe("**«one two»**");
  });

  test("stars the selection takes in at its ends count as the mark", () => {
    expect(bold("«**one two**»")).toBe("«one two»");
    expect(italic("«**one two**»")).toBe("***«one two»***");
    expect(italic("**«one two**»")).toBe("***«one two»***");
  });

  test("spaces at the ends of the selection stay outside the mark", () => {
    expect(italic("«some words »and more")).toBe("*«some words»* and more");
    expect(bold("a« b »c")).toBe("a **«b»** c");
  });

  test("quote marks, list markers, task boxes and heading marks stay outside the mark", () => {
    expect(italic("«> quoted text»")).toBe("> *«quoted text»*");
    expect(bold("«> 1. item»")).toBe("> 1. **«item»**");
    expect(italic("«- [ ] task»")).toBe("- [ ] *«task»*");
    expect(bold("«## Title»")).toBe("## **«Title»**");
    expect(italic("«* item»")).toBe("* *«item»*");
    expect(italic("* *«item»*")).toBe("* «item»");
  });

  test("the text of each line is marked on its own", () => {
    expect(italic("«> one\n> two»")).toBe("> *«one*\n> *two»*");
    expect(italic("> *«one*\n> *two»*")).toBe("> «one\n> two»");
    expect(bold("> *«one*\n> *two»*")).toBe("> ***«one***\n> ***two»***");
  });

  test("over several lines the mark goes on for the lines without it", () => {
    expect(bold("«**one**\ntwo»")).toBe("**«one**\n**two»**");
    expect(bold("**«one**\n**two»**")).toBe("«one\ntwo»");
    expect(italic("«**one**\n*two*»")).toBe("***«one***\n*two»*");
  });

  test("a whole line selected with its line break marks that line alone", () => {
    expect(bold("«> quoted\n»next")).toBe("> **«quoted»**\nnext");
  });

  test("a cursor gets an empty pair, and loses one", () => {
    expect(bold("a|b")).toBe("a**|**b");
    expect(bold("a**|**b")).toBe("a|b");
    expect(italic("a**|**b")).toBe("a***|***b");
    expect(italic("- |")).toBe("- *|*");
  });

  test("a selection of blanks alone changes nothing", () => {
    expect(italic("a«  »b")).toBe("a«  »b");
  });
});
