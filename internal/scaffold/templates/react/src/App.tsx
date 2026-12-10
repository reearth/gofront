import { useState } from "react";

export function App() {
  const [count, setCount] = useState(0);
  return (
    <main>
      <h1>{{name}}</h1>
      <p>
        Edit <code>src/App.tsx</code> and save: the page reloads by itself.
      </p>
      <button type="button" onClick={() => setCount((c) => c + 1)}>
        Clicked {count} {count === 1 ? "time" : "times"}
      </button>
      <p className="muted">
        Built with gofront in {import.meta.env.MODE} mode.
      </p>
    </main>
  );
}
