import { describe, expect, test } from "vitest";
import Ajv from "ajv-draft-04";
import { EditorState } from "@codemirror/state";
import schema from "./adf-schema.json";
import { imagePaste } from "../src/imagepaste";
import { parse, target } from "../src/targets";
import type { ADFNode } from "../src/targets/jira";

const validate = new Ajv({ strict: false, allErrors: true }).compile(schema);
const jira = target("jira");

/** Exports for a host that keeps images, and checks the result against Atlassian's schema. */
function adf(markdown: string, stores = true): ADFNode[] {
  const doc: ADFNode = JSON.parse(jira.export(parse(jira, markdown, stores)).body);
  if (!validate(doc)) throw new Error("invalid ADF: " + JSON.stringify(validate.errors?.slice(0, 3), null, 1));
  return doc.content!;
}

const para = (text: string) => ({ type: "paragraph", content: [{ type: "text", text }] });
const media = (id: string, alt?: string) => ({
  type: "mediaSingle",
  attrs: { layout: "center" },
  content: [{ type: "media", attrs: { type: "file", id, collection: "", ...(alt ? { alt } : {}) } }],
});

describe("images the host keeps", () => {
  test("an image divides its paragraph", () => {
    expect(adf("before\n![](a.png)\nafter")).toEqual([para("before"), media("a.png"), para("after")]);
    expect(adf("![the gate](<my%20map.png>)")).toEqual([media("my map.png", "the gate")]);
    expect(adf("![](a.png)![](b.png)")).toEqual([media("a.png"), media("b.png")]);
  });

  test("an image in a list, a quote and a panel", () => {
    expect(adf("- one\n  ![](a.png)")[0].content![0].content).toEqual([para("one"), media("a.png")]);
    expect(adf("> said\n> ![](a.png)")[0].content).toEqual([para("said"), media("a.png")]);
    expect(adf("> [!note]\n> ![](a.png)\n> after")[0].content).toEqual([media("a.png"), para("after")]);
    expect(adf("> [!note] Title")[0].content).toHaveLength(1);
  });

  test("other images stay links", () => {
    const link = (md: string, stores = true) => JSON.stringify(adf(md, stores));
    for (const md of ["![x](https://example.com/a.png)", "# ![x](a.png)", "| a |\n|---|\n| ![x](a.png) |", "**![x](a.png)**"]) {
      expect(link(md), md).not.toContain("media");
      expect(link(md), md).toContain('"href"');
    }
    expect(link("![x](a.png)", false)).not.toContain("media");
  });

  test("only an image sent as a link is marked", () => {
    const marked = (md: string, stores = true) => jira.unsupported!(parse(jira, md, stores)).length;
    expect(marked("![](a.png)")).toBe(0);
    expect(marked("![](a.png)", false)).toBe(1);
    expect(marked("![](https://example.com/a.png)")).toBe(1);
    expect(marked("# ![](a.png)")).toBe(1);
  });
});

describe("pasting an image", () => {
  /** Pastes over the text between two bars, or at one, and shows the cursor as a bar. */
  const paste = (text: string, name = "a.png", wiki = false) => {
    const [head, middle, tail] = text.split("|").length === 3 ? text.split("|") : [text.split("|")[0], "", text.split("|")[1]];
    const state = EditorState.create({
      doc: head + middle + tail,
      selection: { anchor: head.length, head: head.length + middle.length },
    });
    const after = state.update(imagePaste(state, name, wiki)).state;
    const at = after.selection.main.head;
    return after.sliceDoc(0, at) + "|" + after.sliceDoc(at);
  };

  test("the image has a line of its own", () => {
    expect(paste("|")).toBe("![](a.png)\n|");
    expect(paste("one |two")).toBe("one \n![](a.png)\n|two");
    expect(paste("one\n|\ntwo")).toBe("one\n![](a.png)\n|\ntwo");
    expect(paste("- |")).toBe("- ![](a.png)\n|");
    expect(paste("a |selected| b")).toBe("a \n![](a.png)\n| b");
  });

  test("the name is escaped as an address", () => {
    expect(paste("|", "my map (1).png")).toBe("![](my%20map%20%281%29.png)\n|");
    expect(paste("|", "my map.png", true)).toBe("![[my map.png]]\n|");
  });
});
