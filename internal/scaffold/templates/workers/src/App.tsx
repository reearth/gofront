import { useEffect, useState } from "react";

export function App() {
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    fetch("/api/hello")
      .then((res) => {
        if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
        return res.json() as Promise<{ message: string }>;
      })
      .then((body) => setMessage(body.message))
      .catch((err: unknown) => setError(String(err)));
  }, []);
  return (
    <main>
      <h1>{{name}}</h1>
      {error ? (
        <p className="error">The Worker did not answer: {error}</p>
      ) : (
        message && <p className="message">{message}</p>
      )}
      <p>
        Edit <code>src/App.tsx</code> or <code>api.go</code> and save: the page
        reloads by itself, and the Worker is rebuilt first.
      </p>
      <p className="muted">
        Built with gofront in {import.meta.env.MODE} mode.
      </p>
    </main>
  );
}
