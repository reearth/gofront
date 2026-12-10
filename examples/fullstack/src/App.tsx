import { type FormEvent, useEffect, useState } from "react";
import { addTodo, deleteTodo, listTodos, setDone, type Todo } from "./api";

export function App() {
  const [todos, setTodos] = useState<Todo[]>([]);
  const [title, setTitle] = useState("");
  const [error, setError] = useState("");

  const run = async (f: () => Promise<unknown>) => {
    try {
      await f();
      setTodos(await listTodos());
      setError("");
    } catch (e) {
      setError(String(e));
    }
  };

  useEffect(() => {
    listTodos()
      .then(setTodos)
      .catch((e) => setError(String(e)));
  }, []);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const t = title.trim();
    if (!t) return;
    setTitle("");
    run(() => addTodo(t));
  };

  return (
    <main>
      <h1>Todos</h1>
      <p className="lead">
        A React page and a Go API in one binary: <code>go generate</code> builds
        the page with gofront, and <code>go build</code> embeds it.
      </p>
      <form onSubmit={submit}>
        <input
          aria-label="New todo"
          placeholder="What needs doing?"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
        <button type="submit">Add</button>
      </form>
      {error && <p className="error">{error}</p>}
      <ul className="todos">
        {todos.map((t) => (
          <li key={t.id} className={t.done ? "todo done" : "todo"}>
            <label>
              <input
                type="checkbox"
                checked={t.done}
                onChange={() => run(() => setDone(t.id, !t.done))}
              />
              {t.title}
            </label>
            <button
              type="button"
              aria-label={`Delete ${t.title}`}
              onClick={() => run(() => deleteTodo(t.id))}
            >
              ×
            </button>
          </li>
        ))}
      </ul>
      {todos.length === 0 && <p className="empty">Nothing to do.</p>}
    </main>
  );
}
