import { afterEach, beforeEach, expect, test, userEvent } from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { App } from "./App";

// gofront test runs this file in headless Chrome: clicks are real, and the
// router changes the page's real URL.

let root: Root | undefined;
let container: HTMLElement;

const heading = () => container.querySelector("h1")?.textContent;

function link(text: string) {
  const a = [...container.querySelectorAll("a")].find(
    (el) => el.textContent === text,
  );
  if (!a) throw new Error(`no link ${text}`);
  return a;
}

beforeEach(() => {
  history.replaceState(null, "", "/");
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  flushSync(() => root?.render(<App />));
});

afterEach(() => {
  root?.unmount();
  document.body.replaceChildren();
});

test("the counter counts", async () => {
  const button = container.querySelector("button.counter");
  if (!button) throw new Error("no counter");
  await userEvent.click(button);
  await userEvent.click(button);
  expect(button.textContent).toBe("Clicked 2 times");
});

test("links route on the client", async () => {
  await userEvent.click(link("Stack"));
  expect(location.pathname).toBe("/stack");
  expect(heading()).toBe("The stack");

  await userEvent.click(link("esbuild"));
  expect(location.pathname).toBe("/stack/esbuild");
  expect(heading()).toBe("esbuild");

  history.back();
  await new Promise((r) => addEventListener("popstate", r, { once: true }));
  await new Promise(requestAnimationFrame);
  expect(heading()).toBe("The stack");
});
