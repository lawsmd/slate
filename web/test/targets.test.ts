import { describe, expect, test } from "vitest";
import { toDoc, type DocNode } from "../src/doc";
import { parse, target, targets } from "../src/targets";

describe("targets", () => {
  test("every target exports the document it is given", () => {
    for (const t of Object.values(targets)) {
      const out = t.export(parse(t, "# Title\n\nSome *text*.\n"));
      expect(out.mime, t.name).not.toBe("");
      expect(out.body, t.name).not.toBe("");
    }
  });

  test("an unknown name is an error that lists the names", () => {
    expect(() => target("nowhere")).toThrow(/markdown, jira/);
  });

  test("markdown exports and imports the text unchanged", () => {
    const text = "- [ ] a task\n\n| a | b |\n|---|---|\n| 1 | 2 |\n";
    const t = target("markdown");
    expect(t.export(parse(t, text))).toEqual({ mime: "text/markdown", body: text });
    expect(t.import!(text)).toBe(text);
  });

  test("text exports the text unchanged and parses none of it", () => {
    const text = "# not a heading\n\n*stars* and `ticks`\n";
    const t = target("text");
    expect(t.export(parse(t, text))).toEqual({ mime: "text/plain", body: text });
    expect(t.import!(text)).toBe(text);
    expect(toDoc(parse(t, text)).root.children).toBeUndefined();
  });

  test("markdown reads front matter as one block", () => {
    const t = target("markdown");
    const types = (text: string) => toDoc(parse(t, text)).root.children!.map((c) => c.type);
    const block = "---\ntitle: A note\ntags:\n  - one\n---";
    const doc = toDoc(parse(t, block + "\n\n# Heading\n"));
    expect(doc.root.children!.map((c) => c.type)).toEqual(["Frontmatter", "ATXHeading1"]);
    expect(doc.root.children![0]).toEqual({ type: "Frontmatter", from: 0, to: block.length });
    // "..." closes the block too.
    expect(types("---\na: b\n...\ntext\n")).toEqual(["Frontmatter", "Paragraph"]);
    // With no closing line it runs to the end, as an open code fence does.
    expect(types("---\na: b\n\n# Heading\n")).toEqual(["Frontmatter"]);
    // A rule that opens the document, and a block further down, are not front matter.
    expect(types("---\n\ntext\n")).toEqual(["HorizontalRule", "Paragraph"]);
    expect(types("text\n\n---\na: b\n---\n")).not.toContain("Frontmatter");
    // Jira comments have none.
    expect(toDoc(parse(target("jira"), block + "\n")).root.children!.map((c) => c.type)).not.toContain("Frontmatter");
  });

  test("jira exports ADF", () => {
    const t = target("jira");
    const out = t.export(parse(t, "Hello **there**."));
    expect(out.mime).toBe("application/json");
    expect(JSON.parse(out.body)).toEqual({
      version: 1,
      type: "doc",
      content: [
        {
          type: "paragraph",
          content: [
            { type: "text", text: "Hello " },
            { type: "text", text: "there", marks: [{ type: "strong" }] },
            { type: "text", text: "." },
          ],
        },
      ],
    });
  });

  test("jira names what it cannot carry", () => {
    const t = target("jira");
    const text = "Fine text.\n\n![chart](chart.png)\n\n<div>raw</div>\n";
    const found = t.unsupported!(parse(t, text));
    expect(found.map((loss) => text.slice(loss.from, loss.to))).toEqual(["![chart](chart.png)", "<div>raw</div>"]);
    expect(found[0].reason).toMatch(/link/);
    expect(t.unsupported!(parse(t, "Plain **text** with a [link](https://example.com)."))).toEqual([]);
  });
});

describe("the tree for a host", () => {
  test("offsets count UTF-8 bytes", () => {
    const text = "é *ü* 😀 `x`";
    const doc = toDoc(parse(target("markdown"), text));
    const bytes = new TextEncoder().encode(doc.markdown);
    const slice = (n: DocNode) => new TextDecoder().decode(bytes.slice(n.from, n.to));
    expect(doc.root.type).toBe("Document");
    expect(slice(doc.root)).toBe(text);
    const paragraph = doc.root.children![0];
    expect(paragraph.type).toBe("Paragraph");
    const byType = (type: string) => paragraph.children!.find((c) => c.type === type)!;
    expect(slice(byType("Emphasis"))).toBe("*ü*");
    expect(slice(byType("InlineCode"))).toBe("`x`");
  });
});

describe("a rule of dashes under text", () => {
  const types = (name: string, text: string) => toDoc(parse(target(name), text)).root.children!.map((c) => c.type);

  test("is a rule, and the text stays a paragraph, in every Markdown target", () => {
    for (const name of ["markdown", "obsidian", "jira"]) {
      expect(types(name, "text\n---\nmore\n"), name).toEqual(["Paragraph", "HorizontalRule", "Paragraph"]);
      expect(types(name, "text\n\n---\n"), name).toEqual(["Paragraph", "HorizontalRule"]);
    }
  });

  test("a line of = under text still makes a heading", () => {
    expect(types("markdown", "Title\n===\n")).toEqual(["SetextHeading1"]);
    expect(types("markdown", "Title\n=== x\n")).toEqual(["Paragraph"]);
    // A line that leaves out the quote's marks continues the quoted paragraph.
    expect(types("markdown", "> Title\n===\n")).toEqual(["Blockquote"]);
    const quoted = toDoc(parse(target("markdown"), "> Title\n> ===\n")).root.children![0];
    expect(quoted.children!.map((c) => c.type)).toContain("SetextHeading1");
  });

  test("inside a quote it is a rule too", () => {
    const doc = toDoc(parse(target("markdown"), "> text\n> ---\n"));
    expect(doc.root.children![0].children!.map((c) => c.type)).toEqual(["QuoteMark", "Paragraph", "QuoteMark", "HorizontalRule"]);
  });

  test("is exported with an empty line above it", () => {
    for (const name of ["markdown", "obsidian"]) {
      const t = target(name);
      const out = (text: string) => t.export(parse(t, text)).body;
      expect(out("text\n---\nmore\n"), name).toBe("text\n\n---\nmore\n");
      expect(out("> text\n> ---\n"), name).toBe("> text\n>\n> ---\n");
      expect(out("text\n\n---\n"), name).toBe("text\n\n---\n");
      expect(out("---\na: b\n---\n\ntext\n***\n"), name).toBe("---\na: b\n---\n\ntext\n***\n");
    }
  });
});
