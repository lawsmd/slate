import { EditorView, WidgetType } from "@codemirror/view";
import { toADF, type ADFNode } from "./targets/jira";
import { followDrawn } from "./follow";
import { openLanguagePicker } from "./langpicker";

export class BulletWidget extends WidgetType {
  eq(): boolean {
    return true;
  }
  toDOM(): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-bullet";
    el.textContent = "•";
    return el;
  }
}

export class RuleWidget extends WidgetType {
  eq(): boolean {
    return true;
  }
  toDOM(): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-hr";
    return el;
  }
}

export class CheckboxWidget extends WidgetType {
  constructor(readonly checked: boolean) {
    super();
  }
  eq(other: CheckboxWidget): boolean {
    return other.checked === this.checked;
  }
  toDOM(view: EditorView): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-check" + (this.checked ? " sl-check-on" : "");
    el.textContent = this.checked ? "✓" : "";
    el.addEventListener("mousedown", (e) => {
      e.preventDefault();
      const pos = view.posAtDOM(el);
      if (/^\[[ xX]\]$/.test(view.state.sliceDoc(pos, pos + 3))) {
        view.dispatch({ changes: { from: pos + 1, to: pos + 2, insert: this.checked ? " " : "x" } });
      }
    });
    return el;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

export class MentionWidget extends WidgetType {
  constructor(readonly label: string) {
    super();
  }
  eq(other: MentionWidget): boolean {
    return other.label === this.label;
  }
  toDOM(): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-mention";
    el.textContent = this.label;
    return el;
  }
}

/** Stands for the `#` between a note and a heading in a wiki link. */
export class AnchorWidget extends WidgetType {
  eq(): boolean {
    return true;
  }
  toDOM(): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-link";
    el.textContent = " > ";
    return el;
  }
}

export class CalloutWidget extends WidgetType {
  constructor(readonly kind: string, readonly withTitle: boolean) {
    super();
  }
  eq(other: CalloutWidget): boolean {
    return other.kind === this.kind && other.withTitle === this.withTitle;
  }
  toDOM(): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-callout-label";
    const name = this.kind.charAt(0).toUpperCase() + this.kind.slice(1).toLowerCase();
    el.textContent = this.withTitle ? "● " : "● " + name;
    return el;
  }
}

/** The header of a code block: its language, which opens the picker. */
export class LanguageWidget extends WidgetType {
  constructor(readonly language: string) {
    super();
  }
  eq(other: LanguageWidget): boolean {
    return other.language === this.language;
  }
  toDOM(view: EditorView): HTMLElement {
    const el = document.createElement("span");
    el.className = "sl-lang";
    el.textContent = (this.language || "plain text") + " ▾";
    el.addEventListener("mousedown", (e) => {
      e.preventDefault();
      openLanguagePicker(view, view.posAtDOM(el));
    });
    return el;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

/**
 * A table drawn as a grid. A click puts the cursor in its source text, or
 * follows the link it is on. With `wiki` set, the cells' wiki links are drawn,
 * and those to the `missing` targets are drawn as links that name nothing.
 */
export class TableWidget extends WidgetType {
  constructor(readonly source: string, readonly wiki = false, readonly missing: readonly string[] = []) {
    super();
  }
  eq(other: TableWidget): boolean {
    return other.source === this.source && other.wiki === this.wiki && other.missing.join("\n") === this.missing.join("\n");
  }
  toDOM(view: EditorView): HTMLElement {
    const wrap = document.createElement("div");
    wrap.className = "sl-table-wrap";
    const table = document.createElement("table");
    table.className = "sl-table";
    const node = toADF(this.source).content?.[0];
    for (const row of node?.type === "table" ? node.content ?? [] : []) {
      const tr = table.insertRow();
      for (const cell of row.content ?? []) {
        const el = document.createElement(cell.type === "tableHeader" ? "th" : "td");
        el.append(inlineDOM(cell.content?.[0]?.content ?? [], this.wiki, this.missing));
        tr.append(el);
      }
    }
    wrap.append(table);
    wrap.addEventListener("mousedown", (e) => {
      e.preventDefault();
      if (followDrawn(e)) return;
      view.dispatch({ selection: { anchor: view.posAtDOM(wrap) } });
      view.focus();
    });
    return wrap;
  }
  ignoreEvent(): boolean {
    return true;
  }
}

const markTags: Record<string, string> = { strong: "strong", em: "em", strike: "s", code: "code", link: "span" };

const wikiLink = /(!?)\[\[([^[\]|]+)(?:\|([^[\]]*))?\]\]/g;

/** Text with its wiki links drawn as links that `followDrawn` can follow. */
function wikiText(text: string, missing: readonly string[]): Node {
  const out = document.createDocumentFragment();
  let last = 0;
  for (const m of text.matchAll(wikiLink)) {
    out.append(text.slice(last, m.index));
    // In a table the divider is written with a backslash before it.
    const href = (m[3] === undefined ? m[2] : m[2].replace(/\\$/, "")).trim();
    const el = document.createElement("span");
    el.className = missing.includes(href.replace(/#.*$/, "").trim()) ? "sl-link sl-unresolved" : "sl-link";
    el.dataset.href = href;
    el.dataset.wiki = "1";
    if (m[1]) el.dataset.embed = "1";
    const sized = m[1] !== "" && /^\s*\d+(?:x\d+)?\s*$/.test(m[3] ?? "");
    el.textContent = (!sized && m[3]) || href.replace(/^#/, "").replace(/#/g, " > ");
    out.append(el);
    last = m.index + m[0].length;
  }
  out.append(text.slice(last));
  return out;
}

/** Draws exported inline nodes, for content shown outside the editable text. */
export function inlineDOM(nodes: ADFNode[], wiki = false, missing: readonly string[] = []): DocumentFragment {
  const out = document.createDocumentFragment();
  for (const node of nodes) {
    if (node.type === "hardBreak") {
      out.append(document.createElement("br"));
    } else if (node.type === "mention") {
      const el = document.createElement("span");
      el.className = "sl-mention";
      el.textContent = String(node.attrs?.text ?? "");
      out.append(el);
    } else if (node.type === "text") {
      let el: Node = wiki ? wikiText(node.text ?? "", missing) : document.createTextNode(node.text ?? "");
      for (const mark of node.marks ?? []) {
        const wrapper = document.createElement(markTags[mark.type] ?? "span");
        if (mark.type === "link") {
          wrapper.className = "sl-link";
          wrapper.dataset.href = String(mark.attrs?.href ?? "");
        }
        if (mark.type === "code") wrapper.className = "sl-icode";
        wrapper.append(el);
        el = wrapper;
      }
      out.append(el);
    }
  }
  return out;
}
