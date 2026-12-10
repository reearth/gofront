// Client for the Go API in main.go. The page and the API share an origin:
// in production the Go server serves both, and in development
// "gofront dev --proxy /api=:8080" forwards /api to it.

export type Todo = {
  id: number;
  title: string;
  done: boolean;
};

async function call<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const res = await fetch(`/api${path}`, {
    method,
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    throw new Error(`${method} /api${path}: ${res.status} ${await res.text()}`);
  }
  return res.status === 204 ? (undefined as T) : res.json();
}

export const listTodos = () => call<Todo[]>("GET", "/todos");
export const addTodo = (title: string) =>
  call<Todo>("POST", "/todos", { title });
export const setDone = (id: number, done: boolean) =>
  call<Todo>("PATCH", `/todos/${id}`, { done });
export const deleteTodo = (id: number) => call<void>("DELETE", `/todos/${id}`);
