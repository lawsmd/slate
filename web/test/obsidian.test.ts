import { describe, expect, test } from "vitest";
import type { SyntaxNode } from "@lezer/common";
import { wikiParts } from "../src/syntax";
import { parse, target } from "../src/targets";

/** The nodes of that name in a document, each as its name and its children's text by name. */
function found(text: string, names: string[], targetName = "obsidian") {
  const { tree } = parse(target(targetName), text);
  const out: Record<string, string>[] = [];
  tree.iterate({
    enter(ref) {
      if (!names.includes(ref.name)) return;
      const node: SyntaxNode = ref.node;
      const parts: Record<string, string> = { is: ref.name, text: text.slice(node.from, node.to) };
      for (let c = node.firstChild; c; c = c.nextSibling) {
        if (c.name !== "WikiMark") parts[c.name] = text.slice(c.from, c.to);
      }
      out.push(parts);
    },
  });
  return out;
}

const links = (text: string, targetName?: string) => found(text, ["WikiLink", "WikiEmbed"], targetName);

describe("wiki links", () => {
  test("a link names a note, a place in it and the text to show", () => {
    expect(links("See [[Eye of Felix]].")).toEqual([
      { is: "WikiLink", text: "[[Eye of Felix]]", WikiTarget: "Eye of Felix" },
    ]);
    expect(links("[[Skyfleet|Admiral]]")).toEqual([
      { is: "WikiLink", text: "[[Skyfleet|Admiral]]", WikiTarget: "Skyfleet", WikiAlias: "Admiral" },
    ]);
    expect(links("[[Lugsden#5. Eastpark|Eastpark]]")).toEqual([
      {
        is: "WikiLink",
        text: "[[Lugsden#5. Eastpark|Eastpark]]",
        WikiTarget: "Lugsden",
        WikiAnchor: "#5. Eastpark",
        WikiAlias: "Eastpark",
      },
    ]);
    expect(links("[[#Ayda]]")).toEqual([{ is: "WikiLink", text: "[[#Ayda]]", WikiAnchor: "#Ayda" }]);
    expect(links("[[Shezari#^1df667]]")).toEqual([
      { is: "WikiLink", text: "[[Shezari#^1df667]]", WikiTarget: "Shezari", WikiAnchor: "#^1df667" },
    ]);
  });

  test("an embed is a link with ! before it", () => {
    expect(links("![[Citadel Cruor DM Map.jpg]] and ![[map.png|300]]")).toEqual([
      { is: "WikiEmbed", text: "![[Citadel Cruor DM Map.jpg]]", WikiTarget: "Citadel Cruor DM Map.jpg" },
      { is: "WikiEmbed", text: "![[map.png|300]]", WikiTarget: "map.png", WikiAlias: "300" },
    ]);
    // An image keeps its own form.
    expect(links("![alt](a.png)")).toEqual([]);
  });

  test("names with punctuation and other scripts are read whole", () => {
    const names = ["Ss'ath'erel", "Infinite Majesties (NW)", "Hone no Kyūden", "Style — Document Conventions", "A & B"];
    for (const name of names) {
      expect(links(`[[${name}]]`), name).toEqual([{ is: "WikiLink", text: `[[${name}]]`, WikiTarget: name }]);
    }
  });

  test("in a table the divider is written with a backslash", () => {
    const text = "| who | what |\n| --- | --- |\n| [[Skudiferous the Sensational\\|Skudiferous]] | bard |\n";
    expect(links(text)).toEqual([
      {
        is: "WikiLink",
        text: "[[Skudiferous the Sensational\\|Skudiferous]]",
        WikiTarget: "Skudiferous the Sensational",
        WikiAlias: "Skudiferous",
      },
    ]);
  });

  test("what is not a link stays text", () => {
    for (const text of ["[[]]", "[[ ]]", "[[|alias]]", "[[open", "[[two\nlines]]", "`[[code]]`", "[[a[b]]"]) {
      expect(links(text), text).toEqual([]);
    }
    // An ordinary link is still one.
    expect(found("[text](https://example.com)", ["Link"])).toHaveLength(1);
  });

  test("only the obsidian target reads them", () => {
    expect(links("[[Note]]", "markdown")).toEqual([]);
    expect(links("[[Note]]", "jira")).toEqual([]);
  });

  test("wikiParts splits the note from the place in it", () => {
    expect(wikiParts("Note")).toEqual({ target: "Note", anchor: "" });
    expect(wikiParts(" Lugsden#5. Eastpark ")).toEqual({ target: "Lugsden", anchor: "5. Eastpark" });
    expect(wikiParts("#Ayda")).toEqual({ target: "", anchor: "Ayda" });
    expect(wikiParts("Shezari#^1df667")).toEqual({ target: "Shezari", anchor: "^1df667" });
  });
});

describe("tags and block names", () => {
  const tags = (text: string) => found(text, ["Tag"]).map((t) => t.text);
  const ids = (text: string) => found(text, ["BlockId"]).map((t) => t.text);

  test("a tag starts a word", () => {
    expect(tags("#loot and #loot/lugsden, not a#b or https://x.test/#top")).toEqual(["#loot", "#loot/lugsden"]);
    expect(tags("item #5 and #5e")).toEqual(["#5e"]);
    expect(tags("# Heading\n\n## Another #tagged\n")).toEqual(["#tagged"]);
    expect(tags("`#code`")).toEqual([]);
  });

  test("a block name ends a line", () => {
    expect(ids("Some text ^1df667\n")).toEqual(["^1df667"]);
    expect(ids("- an item ^sfa-entry\n- another\n")).toEqual(["^sfa-entry"]);
    expect(ids("x^2 and a ^caret in the middle\n")).toEqual([]);
  });

  test("the note is exported as typed", () => {
    const text = "---\ntags: [a]\n---\n\n[[Note|shown]] ![[x.png]] #tag ^id\n";
    const t = target("obsidian");
    expect(t.export(parse(t, text))).toEqual({ mime: "text/markdown", body: text });
  });
});
