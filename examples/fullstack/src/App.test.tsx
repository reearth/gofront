import {
  afterEach,
  beforeEach,
  expect,
  test,
  userEvent,
  vi,
} from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { App } from "./App";
import type { Todo } from "./api";

// These tests run the page in headless Chrome with a fake API in place of
// fetch; e2e_test.go runs it against the Go server.

let root: Root | undefined;
let todos: Todo[];

// fakeAPI answers the requests of api.ts from the todos above.
async function fakeAPI(input: RequestInfo | URL, init?: RequestInit) {
  const url = String(input);
  const method = init?.method ?? "GET";
  const body = init?.body ? JSON.parse(String(init.body)) : undefined;
  const id = Number(url.split("/").pop());
  if (method === "GET") return Response.json(todos);
  if (method === "POST") {
    const todo = { id: todos.length + 1, title: body.title, done: false };
    todos.push(todo);
    return Response.json(todo, { status: 201 });
  }
  if (method === "PATCH") {
    todos = todos.map((t) => (t.id === id ? { ...t, done: body.done } : t));
    return Response.json(todos.find((t) => t.id === id));
  }
  todos = todos.filter((t) => t.id !== id);
  return new Response(null, { status: 204 });
}

function render() {
  const container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  flushSync(() => root?.render(<App />));
  return container;
}

const items = (c: HTMLElement) =>
  [...c.querySelectorAll(".todo")].map((li) => li.textContent);

beforeEach(() => {
  todos = [{ id: 1, title: "Write tests", done: false }];
  vi.spyOn(window, "fetch").mockImplementation(fakeAPI);
});

afterEach(() => {
  root?.unmount();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

test("lists, adds, completes and deletes todos", async () => {
  const c = render();
  await vi.waitFor(() => expect(items(c)).toEqual(["Write tests×"]));

  const input = c.querySelector("input[aria-label='New todo']");
  if (!input) throw new Error("no input");
  await userEvent.type(input, "Ship it\r");
  await vi.waitFor(() =>
    expect(items(c)).toEqual(["Write tests×", "Ship it×"]),
  );
  expect(todos[1]).toEqual({ id: 2, title: "Ship it", done: false });

  const box = c.querySelector(".todo input[type=checkbox]");
  if (!box) throw new Error("no checkbox");
  await userEvent.click(box);
  await vi.waitFor(() => expect(c.querySelector(".todo.done")).toBeTruthy());

  const del = c.querySelector("[aria-label='Delete Ship it']");
  if (!del) throw new Error("no delete button");
  await userEvent.click(del);
  await vi.waitFor(() => expect(items(c)).toEqual(["Write tests×"]));
});

test("shows the API's error", async () => {
  vi.spyOn(window, "fetch").mockResolvedValue(
    new Response("database down", { status: 500 }),
  );
  const c = render();
  await vi.waitFor(() =>
    expect(c.querySelector(".error")?.textContent).toContain("database down"),
  );
});
