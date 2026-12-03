// Wiki links and the host. After `[[` the host's search completes a note's
// name. The host also says which links name nothing, and live.ts draws those
// dimmed. Both are off until the host turns them on.

import type { CompletionContext, CompletionResult } from "@codemirror/autocomplete";
import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import { type EditorState, StateEffect, StateField } from "@codemirror/state";
import { type EditorView, ViewPlugin, type ViewUpdate } from "@codemirror/view";
import { isolateHistory } from "@codemirror/commands";
import { origin } from "./edits";
import { requestHost } from "./host";

/** A note or a file the host offers for a link. */
export interface LinkChoice {
  /** What goes between the brackets. */
  text: string;
  /** What the list shows. */
  name: string;
  /** Shown beside the name, such as the note's folder. */
  detail?: string;
}

let completing = false;
let checking = false;

/** Turns the completion of a link's target on or off. */
export function setCompleting(on: boolean): void {
  completing = on;
}

/** Turns the search for links that name nothing on or off. */
export function setChecking(view: EditorView, on: boolean): void {
  checking = on;
  refreshLinks(view);
}

/** Completes the note's name typed after `[[` or `![[` from the host's search. */
export async function linkSource(context: CompletionContext): Promise<CompletionResult | null> {
  if (!completing) return null;
  const match = context.matchBefore(/!?\[\[[^[\]|#\n]*/);
  if (!match) return null;
  for (let n = syntaxTree(context.state).resolveInner(match.from, 1); n.parent; n = n.parent) {
    if (/Code/.test(n.name)) return null;
  }
  const embed = match.text.startsWith("!");
  const from = match.from + (embed ? 3 : 2);
  const found = await requestHost<LinkChoice[]>("links", { query: match.text.slice(from - match.from), embed });
  if (!found?.length || context.aborted) return null;
  return {
    from,
    filter: false,
    options: found.map((choice) => ({
      label: choice.name,
      detail: choice.detail,
      apply(view: EditorView, _completion: unknown, from: number, to: number) {
        // A link that is closed further on, as `[[Na|alias]]` is, keeps its end.
        const rest = view.state.doc.lineAt(to);
        const closed = /^[^[\]\n]*\]\]/.test(view.state.sliceDoc(to, rest.to));
        const after = view.state.sliceDoc(to, to + 2) === "]]" ? 2 : 0;
        view.dispatch({
          changes: { from, to, insert: choice.text + (closed ? "" : "]]") },
          selection: { anchor: from + choice.text.length + (closed ? after : 2) },
          userEvent: "input.complete",
          scrollIntoView: true,
        });
      },
    })),
  };
}

/**
 * Rewrites the wiki links whose target is a key of `targets` to name its
 * value, as after a note is renamed. A link's alias and the place it names
 * stay. The change is one undo step by the writer `by`. Returns how many
 * links changed.
 */
export function retargetLinks(view: EditorView, targets: Record<string, string>, by: string): number {
  const { state } = view;
  const changes: { from: number; to: number; insert: string }[] = [];
  const tree = ensureSyntaxTree(state, state.doc.length, 500) ?? syntaxTree(state);
  tree.iterate({
    enter(node) {
      if (node.name !== "WikiTarget") return;
      const written = state.sliceDoc(node.from, node.to);
      const core = written.trim();
      if (!Object.prototype.hasOwnProperty.call(targets, core)) return;
      const from = node.from + written.indexOf(core);
      changes.push({ from, to: from + core.length, insert: targets[core] });
    },
  });
  if (changes.length) {
    view.dispatch({
      changes,
      annotations: [origin.of(by || "host"), isolateHistory.of("full")],
      userEvent: "input.edit",
    });
  }
  return changes.length;
}

const setMissing = StateEffect.define<ReadonlySet<string>>();
const none: ReadonlySet<string> = new Set();

/** The targets of the document's wiki links that name nothing, as written. */
const missingField = StateField.define<ReadonlySet<string>>({
  create: () => none,
  update(value, tr) {
    for (const effect of tr.effects) if (effect.is(setMissing)) return effect.value;
    return value;
  },
});

/** The targets that name nothing. */
export function missingLinks(state: EditorState): ReadonlySet<string> {
  return state.field(missingField, false) ?? none;
}

/** The target of a wiki link as the host is asked about it. */
export function linkTarget(written: string): string {
  return written.replace(/\\$/, "").trim();
}

/** Every distinct target the document's wiki links name. */
function targets(state: EditorState): string[] {
  const out = new Set<string>();
  const tree = ensureSyntaxTree(state, state.doc.length, 100) ?? syntaxTree(state);
  tree.iterate({
    enter(node) {
      if (node.name !== "WikiTarget") return;
      const target = linkTarget(state.sliceDoc(node.from, node.to));
      if (target) out.add(target);
    },
  });
  return [...out].sort();
}

const checker = ViewPlugin.fromClass(
  class {
    timer = 0;
    /** The targets last asked about. */
    asked: string | null = null;
    round = 0;

    constructor(readonly view: EditorView) {}

    update(update: ViewUpdate): void {
      if (update.docChanged) this.soon(this.asked === null ? 0 : 300);
    }

    soon(ms: number): void {
      clearTimeout(this.timer);
      this.timer = window.setTimeout(() => void this.check(false), ms);
    }

    /** Asks the host about the links. Without `again`, only when they have changed. */
    async check(again: boolean): Promise<void> {
      clearTimeout(this.timer);
      if (!checking) return this.set(none);
      const list = targets(this.view.state);
      const key = list.join("\n");
      if (!again && key === this.asked) return;
      this.asked = key;
      const round = ++this.round;
      const gone = list.length ? await requestHost<string[]>("linked", { targets: list }) : [];
      if (gone && round === this.round) this.set(new Set(gone));
    }

    set(now: ReadonlySet<string>): void {
      const old = missingLinks(this.view.state);
      if (old.size === now.size && [...now].every((t) => old.has(t))) return;
      this.view.dispatch({ effects: setMissing.of(now) });
    }

    destroy(): void {
      clearTimeout(this.timer);
    }
  },
);

/** Whether a transaction changed which links name nothing. */
export function missingChanged(tr: { effects: readonly StateEffect<unknown>[] }): boolean {
  return tr.effects.some((effect) => effect.is(setMissing));
}

/** Asks the host again which links name nothing, as after a note is made or renamed. */
export function refreshLinks(view: EditorView): void {
  void view.plugin(checker)?.check(true);
}

/** The extension that keeps track of the links that name nothing. */
export const links = [missingField, checker];
