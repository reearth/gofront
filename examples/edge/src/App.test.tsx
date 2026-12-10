import { afterEach, expect, test, vi } from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { App } from "./App";

// gofront test runs this file in headless Chrome, without the Worker: the API
// is replaced with vi.spyOn. api_test.go tests the Worker's handler.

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
  vi.restoreAllMocks();
});

test("shows the API's message", async () => {
  const fetch = vi
    .spyOn(window, "fetch")
    .mockResolvedValue(Response.json({ message: "Hello from a mock" }));
  const container = render();
  await vi.waitFor(() =>
    expect(container.querySelector(".message")?.textContent).toBe(
      "Hello from a mock",
    ),
  );
  expect(fetch).toHaveBeenCalledWith("/api/hello");
});

test("shows an error when the API fails", async () => {
  vi.spyOn(window, "fetch").mockResolvedValue(
    new Response("", { status: 500, statusText: "Internal Server Error" }),
  );
  const container = render();
  await vi.waitFor(() =>
    expect(container.querySelector(".error")?.textContent).toContain(
      "500 Internal Server Error",
    ),
  );
});
