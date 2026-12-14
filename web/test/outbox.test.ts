import { expect, test } from "vitest";
import { Outbox, type Sent } from "../src/outbox";

/** Lets the outbox's pending steps run. */
const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};

test("messages wait for the stream and are sent in order", async () => {
  const got: string[] = [];
  const box = new Outbox(
    async (body) => {
      got.push(body);
      return "taken";
    },
    async () => {},
  );
  box.push("a");
  box.push("b");
  await settle();
  expect(got).toEqual([]);
  box.setOpen(true);
  box.push("c");
  await settle();
  expect(got).toEqual(["a", "b", "c"]);
});

test("a message that did not arrive is sent again before the next", async () => {
  const answers: Sent[] = ["retry", "retry", "taken", "taken"];
  const got: string[] = [];
  let waits = 0;
  const box = new Outbox(
    async (body) => {
      got.push(body);
      return answers.shift()!;
    },
    async () => {
      waits++;
    },
  );
  box.setOpen(true);
  box.push("a");
  box.push("b");
  await settle();
  expect(got).toEqual(["a", "a", "a", "b"]);
  expect(waits).toBe(2);
});

test("a refusal drops what waits and sends nothing more", async () => {
  const got: string[] = [];
  let refused = 0;
  const box = new Outbox(
    async (body) => {
      got.push(body);
      return "refused";
    },
    async () => {},
    () => refused++,
  );
  box.setOpen(true);
  box.push("a");
  box.push("b");
  await settle();
  box.push("c");
  await settle();
  expect(got).toEqual(["a"]);
  expect(refused).toBe(1);
});
