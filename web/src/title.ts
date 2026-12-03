// The document's name as a title above the text, as Obsidian shows a note's
// file name. The user can edit it. The page tells the host the new name, and
// the host answers by setting the name that now holds.

import { Prec, StateEffect, StateField } from "@codemirror/state";
import { Decoration, EditorView, keymap, WidgetType } from "@codemirror/view";
import { notifyHost } from "./host";

/** The name the host last set, and how many times it has set one. */
interface Named {
  name: string;
  count: number;
}

const setName = StateEffect.define<string>();

/** The title's text box while it is on the page. */
let box: HTMLTextAreaElement | null = null;
/** The name the host was last told, so that leaving the box twice tells it once. */
let told = "";
/** The title had the focus when the host took the focus away. */
let resume = false;

const clean = (text: string) => text.replace(/\s+/g, " ").trim();

/** Tells the host the name in the box, or puts the old one back if the box is empty. */
function commit(el: HTMLTextAreaElement, name: string): void {
  const typed = clean(el.value);
  if (!typed) {
    el.value = name;
  } else if (typed !== name && typed !== told) {
    told = typed;
    notifyHost("name", { name: typed });
  }
}

/** Moves the cursor from the title to the start of the text. */
function toText(view: EditorView): void {
  view.dispatch({ selection: { anchor: 0 }, scrollIntoView: true });
  view.focus();
}

class TitleWidget extends WidgetType {
  constructor(
    readonly name: string,
    readonly count: number,
  ) {
    super();
  }

  // Each time the host sets a name the box is made again, so that a name
  // the host refused does not stay in it.
  eq(other: TitleWidget): boolean {
    return other.name === this.name && other.count === this.count;
  }

  toDOM(view: EditorView): HTMLElement {
    const { name } = this;
    const wrap = document.createElement("div");
    wrap.className = "sl-title-wrap";
    const el = document.createElement("textarea");
    el.className = "sl-title";
    el.rows = 1;
    el.spellcheck = false;
    el.value = name;
    el.addEventListener("input", () => view.requestMeasure()); // a longer name may wrap
    el.addEventListener("blur", () => commit(el, name));
    el.addEventListener("keydown", (event) => {
      switch (event.key) {
        case "Enter":
          event.preventDefault();
          commit(el, name);
          toText(view);
          break;
        case "Escape":
          event.preventDefault();
          el.value = name;
          toText(view);
          break;
        case "ArrowDown":
          // From the title's last line the cursor goes down into the text.
          if (el.selectionEnd === el.value.length || el.scrollHeight < 1.5 * parseFloat(getComputedStyle(el).lineHeight)) {
            event.preventDefault();
            toText(view);
          }
          break;
      }
    });
    wrap.append(el);
    box = el;
    return wrap;
  }

  destroy(dom: HTMLElement): void {
    const el = dom.querySelector("textarea");
    if (!el) return;
    // The box goes when the title scrolls out of view. What was typed is kept.
    if (document.activeElement === el) commit(el, this.name);
    if (box === el) box = null;
  }

  ignoreEvent(): boolean {
    return true;
  }
}

const nameField = StateField.define<Named>({
  create: () => ({ name: "", count: 0 }),
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setName)) value = { name: e.value, count: value.count + 1 };
    return value;
  },
  provide: (field) =>
    EditorView.decorations.from(field, (value) =>
      value.name
        ? Decoration.set([
            Decoration.widget({ widget: new TitleWidget(value.name, value.count), block: true, side: -1 }).range(0),
          ])
        : Decoration.none,
    ),
});

/** Arrow up on the first line of the text moves the cursor into the title. */
const intoTitle = keymap.of([
  {
    key: "ArrowUp",
    run(view) {
      const r = view.state.selection.main;
      if (!box || !r.empty || view.state.doc.lineAt(r.head).number > 1) return false;
      const here = view.coordsAtPos(r.head);
      const first = view.coordsAtPos(0);
      if (!here || !first || Math.abs(here.top - first.top) > 2) return false; // a wrapped line's lower row
      box.focus();
      box.setSelectionRange(box.value.length, box.value.length);
      return true;
    },
  },
]);

// Ahead of blocks.ts, which binds the arrows for code blocks.
export const title = [nameField, Prec.highest(intoTitle)];

/** Shows name as the title. An empty name shows none. */
export function showName(view: EditorView, name: string): void {
  told = "";
  view.dispatch({ effects: setName.of(name) });
}

/** Whether the cursor is in the title. */
export const titleFocused = (): boolean => box !== null && document.activeElement === box;

/** Puts text in the title in place of what is selected there. */
export function titlePaste(view: EditorView, text: string): void {
  if (!box) return;
  box.setRangeText(text.replace(/\s+/g, " "), box.selectionStart, box.selectionEnd, "end");
  view.requestMeasure();
}

/** The text selected in the title. With cut set, it is also removed. */
export function titleSelection(view: EditorView, cut: boolean): string {
  if (!box) return "";
  const text = box.value.slice(box.selectionStart, box.selectionEnd);
  if (cut && text) {
    box.setRangeText("", box.selectionStart, box.selectionEnd, "end");
    view.requestMeasure();
  }
  return text;
}

/**
 * Takes the focus from the title or gives it back, when the host's own focus
 * changes. It reports whether the title is where the focus was or now is.
 */
export function titleFocus(on: boolean): boolean {
  if (!on) {
    resume = titleFocused();
    if (resume) box!.blur();
    return resume;
  }
  if (!resume || !box) return false;
  resume = false;
  box.focus();
  return true;
}
