import { afterEach, expect, test, userEvent, vi } from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { GreetService } from "../bindings/github.com/eukarya-inc/gofront/examples/desktop";
import { App } from "./App";

// gofront test runs this file in headless Chrome without the Go side: the
// bindings and the Wails runtime are replaced with mocks. tests/e2e_test.go
// runs the page against the real services.

vi.mock("../bindings/github.com/eukarya-inc/gofront/examples/desktop", () => ({
  GreetService: { Greet: vi.fn(async (name: string) => `Hi, ${name}`) },
}));
vi.mock("@wailsio/runtime", () => ({
  Events: { On: vi.fn(() => () => {}) },
}));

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

test("greets through the Go service", async () => {
  const c = render();
  const input = c.querySelector("input");
  if (!input) throw new Error("no input");
  await userEvent.type(input, "Wails{Enter}");
  await vi.waitFor(() =>
    expect(c.querySelector(".greeting")?.textContent).toBe("Hi, Wails"),
  );
  expect(vi.mocked(GreetService.Greet)).toHaveBeenCalledWith("Wails");
});
