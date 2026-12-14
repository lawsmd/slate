// A plain-text message as a document: quoted text set off by its depth,
// addresses made into links, the signature dimmed.

/** One run of lines quoted to the same depth. */
interface Run {
  depth: number;
  lines: string[];
}

/** How deep a line is quoted, and the line without its quote marks. */
function quoted(line: string, flowed: boolean): [number, string] {
  let depth = 0;
  let at = 0;
  if (flowed) {
    while (line[at] === ">") {
      depth++;
      at++;
    }
    if (line[at] === " ") at++; // the space that guards a line's first character
    return [depth, line.slice(at)];
  }
  // Without format=flowed a mail program may put a space between the marks.
  for (;;) {
    if (line[at] === ">") {
      depth++;
      at++;
    } else if (line[at] === " " && line[at + 1] === ">") {
      at++;
    } else {
      break;
    }
  }
  if (depth && line[at] === " ") at++;
  return [depth, depth ? line.slice(at) : line];
}

/** The runs of a message. With format=flowed a line that ends in a space goes on in the next. */
function runs(text: string, flowed: boolean, delsp: boolean): Run[] {
  const out: Run[] = [];
  let open = false; // the last line of the last run ended in a space
  // The line end that closes the message opens no line after it.
  for (const raw of text.replace(/\r\n?/g, "\n").replace(/\n$/, "").split("\n")) {
    const [depth, line] = quoted(raw, flowed);
    const last = out[out.length - 1];
    if (flowed && open && last && last.depth === depth) {
      last.lines[last.lines.length - 1] += line.replace(/ $/, delsp ? "" : " ");
    } else if (last && last.depth === depth) {
      last.lines.push(flowed ? line.replace(/ $/, delsp ? "" : " ") : line);
    } else {
      out.push({ depth, lines: [flowed ? line.replace(/ $/, delsp ? "" : " ") : line] });
    }
    // "-- " opens a signature and joins nothing.
    open = flowed && line.endsWith(" ") && line !== "-- ";
  }
  return out;
}

const address = /\b(?:https?:\/\/|mailto:)[^\s<>"]+[^\s<>"'.,;:!?)\]}]|\b[\w.+-]+@[\w-]+(?:\.[\w-]+)+\b/gi;

/** Puts text into an element, with a link for each address in it. */
function linked(doc: Document, into: HTMLElement, text: string): void {
  let from = 0;
  for (const m of text.matchAll(address)) {
    into.append(text.slice(from, m.index));
    const a = doc.createElement("a");
    a.setAttribute("href", "#");
    a.setAttribute("data-sl-href", /^[\w.+-]+@/.test(m[0]) && !/^(https?|mailto):/i.test(m[0]) ? "mailto:" + m[0] : m[0]);
    a.textContent = m[0];
    into.append(a);
    from = m.index + m[0].length;
  }
  into.append(text.slice(from));
}

/** Returns the `html` element of a document that shows a plain-text message. */
export function plain(text: string, flowed: boolean, delsp: boolean): HTMLElement {
  const doc = document.implementation.createHTMLDocument("");
  doc.body.className = "sl-plain";
  const all = runs(text, flowed, delsp);

  // The signature is what follows the last "-- " line that is not quoted.
  let sigRun = -1;
  let sigLine = -1;
  all.forEach((run, i) => {
    if (run.depth) return;
    const at = run.lines.lastIndexOf("-- ");
    const bare = at < 0 ? run.lines.lastIndexOf("--") : at;
    if (bare >= 0) [sigRun, sigLine] = [i, bare];
  });

  const open: HTMLElement[] = [doc.body];
  const block = (lines: string[], cls: string) => {
    if (!lines.length) return;
    const div = doc.createElement("div");
    div.className = cls;
    div.dir = "auto";
    // An empty line that ends a block is drawn only with a line end after it.
    linked(doc, div, lines.join("\n") + (lines[lines.length - 1] === "" ? "\n" : ""));
    open[open.length - 1].append(div);
  };
  all.forEach((run, i) => {
    while (open.length - 1 > run.depth) open.pop();
    while (open.length - 1 < run.depth) {
      const quote = doc.createElement("blockquote");
      quote.className = `sl-q sl-q${Math.min(open.length, 4)}`;
      open[open.length - 1].append(quote);
      open.push(quote);
    }
    if (i === sigRun) {
      block(run.lines.slice(0, sigLine), "sl-text");
      block(run.lines.slice(sigLine), "sl-sig");
    } else {
      block(run.lines, i > sigRun && sigRun >= 0 && !run.depth ? "sl-sig" : "sl-text");
    }
  });
  return doc.documentElement;
}
