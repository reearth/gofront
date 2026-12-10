import { afterEach, expect, test, userEvent } from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { App } from "./App";

// gofront test runs this file in headless Chrome: the component renders into
// a real page, and userEvent clicks it as a user would.

let root: Root | undefined;

function render() {
  const container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  flushSync(() => root?.render(<App />));
  return container;
}

afterEach(() => {
  root?.unmount();
  document.body.replaceChildren();
});

test("the button counts clicks", async () => {
  const button = render().querySelector("button");
  if (!button) throw new Error("no button");
  expect(button.textContent).toBe("Clicked 0 times");
  await userEvent.click(button);
  expect(button.textContent).toBe("Clicked 1 time");
});
