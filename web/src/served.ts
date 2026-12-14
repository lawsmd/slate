// The page in a browser tab, served by `slate FILE --browser`. The page sends
// the host the messages a terminal's page sends through the DevTools
// binding, as POST requests, and takes the host's calls from an event stream.

import { Compartment } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { setHost } from "./host";
import { Outbox, type Sent } from "./outbox";

/** Whether a server gave the page to a browser tab. A terminal's page has no address. */
export const served =
  typeof location !== "undefined" && (location.protocol === "http:" || location.protocol === "https:");

const editable = new Compartment();

/** Goes among the editor's extensions, so that the page can stop taking input. */
export const lock = editable.of(EditorView.editable.of(true));

/** How long the page waits before it sends a message again. */
const retryMs = 500;

/** What the server's stream carries. */
type FromHost =
  | { kind: "call"; fn: string; args: unknown[]; call?: number }
  | { kind: "state"; title: string; saved: boolean; conflict: boolean }
  | { kind: "gone" }
  | { kind: "closed" };

/**
 * Joins the page to its server. `api` holds the functions the host calls, and
 * `revision` returns the count of changes the page has made.
 */
export function serve(view: EditorView, api: object, revision: () => number): void {
  const fns = api as Record<string, (...args: unknown[]) => unknown>;
  const tab = crypto.randomUUID();
  const root = document.documentElement;
  root.classList.add("sl-served");

  /** Why the page takes no more input for good: another tab has the document, or slate stopped. */
  let ended: "gone" | "closed" | null = null;
  let lost = false;
  let conflict = false;

  const notice = document.createElement("div");
  notice.className = "sl-notice";
  notice.hidden = true;
  document.body.appendChild(notice);

  const button = (label: string, run: () => void) => {
    const b = document.createElement("button");
    b.textContent = label;
    b.addEventListener("click", run);
    return b;
  };

  /** Shows what stands between the user and the file, and locks the editor while nothing typed would be kept. */
  function show(): void {
    let text = "";
    const buttons: HTMLElement[] = [];
    if (ended === "closed") {
      text = "slate has stopped. Run it again to go on editing.";
    } else if (ended === "gone") {
      text = "This document is open in another tab.";
      buttons.push(button("Edit here", () => location.reload()));
    } else if (lost) {
      text = "Not connected to slate. Trying again.";
    } else if (conflict) {
      text = "The file changed on disk, and this text has changes that are not saved.";
      buttons.push(
        button("Keep this text", () => outbox.push(JSON.stringify({ type: "keep" }))),
        button("Load the file", () => outbox.push(JSON.stringify({ type: "load" }))),
      );
    }
    notice.replaceChildren(text, ...buttons);
    notice.hidden = text === "";
    const locked = ended !== null || lost;
    if (locked === root.classList.contains("sl-locked")) return;
    root.classList.toggle("sl-locked", locked);
    view.dispatch({ effects: editable.reconfigure(EditorView.editable.of(!locked)) });
    if (locked && document.activeElement instanceof HTMLElement) document.activeElement.blur();
  }

  async function post(body: string): Promise<Sent> {
    try {
      const res = await fetch(`message?tab=${tab}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body,
      });
      if (res.ok) return "taken";
      // The server answers 409 to a tab that no longer has the document.
      return res.status >= 400 && res.status < 500 ? "refused" : "retry";
    } catch {
      return "retry";
    }
  }

  const outbox = new Outbox(
    post,
    () => new Promise((resolve) => setTimeout(resolve, retryMs)),
    () => {
      ended ??= "gone";
      source.close();
      show();
    },
  );

  setHost((message) => {
    // The terminal's host draws a frame for each blink. A tab draws its own.
    if (message.startsWith('{"type":"blink"')) return;
    outbox.push(message);
  });

  function call(m: { fn: string; args: unknown[]; call?: number }): void {
    let value: unknown;
    let error: string | undefined;
    try {
      const fn = fns[m.fn];
      if (typeof fn !== "function") throw new Error(`the page has no ${m.fn}`);
      value = fn(...(m.args ?? []));
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
    if (m.call !== undefined) outbox.push(JSON.stringify({ type: "result", call: m.call, value, error }));
  }

  const source = new EventSource(`events?tab=${tab}`);
  let opened = false;
  source.onopen = () => {
    lost = false;
    // After a break the host compares revisions, and sends the text again if they differ.
    if (opened) outbox.push(JSON.stringify({ type: "resume", rev: revision() }));
    opened = true;
    outbox.setOpen(true);
    show();
  };
  source.onerror = () => {
    if (ended) return;
    outbox.setOpen(false);
    // The browser tries again by itself unless the server refused the stream.
    if (source.readyState === EventSource.CLOSED) ended = "closed";
    else lost = true;
    show();
  };
  source.onmessage = (event) => {
    const m = JSON.parse(event.data) as FromHost;
    switch (m.kind) {
      case "call":
        call(m);
        break;
      case "state":
        document.title = (m.saved ? "" : "● ") + m.title;
        conflict = m.conflict;
        show();
        break;
      case "gone":
      case "closed":
        ended = m.kind;
        source.close();
        outbox.setOpen(false);
        show();
        break;
    }
  };

  // The browser's own ctrl+s saves the page as a file. Here it saves the document.
  window.addEventListener(
    "keydown",
    (event) => {
      if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "s") {
        event.preventDefault();
        outbox.push(JSON.stringify({ type: "save" }));
      }
    },
    true,
  );
}
