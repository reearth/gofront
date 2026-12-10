import { useState } from "react";
import { Link, Route, Router, Switch, useParams } from "wouter";

type Tool = {
  id: string;
  name: string;
  role: string;
  how: string;
};

const tools: Tool[] = [
  {
    id: "npm",
    name: "npm registry",
    role: "Dependencies",
    how: "gofront resolves package.json against the registry, writes an npm-compatible package-lock.json and unpacks it with npmgo.",
  },
  {
    id: "esbuild",
    name: "esbuild",
    role: "Bundling",
    how: "gofront calls the esbuild Go API to bundle TypeScript, JSX and CSS into hashed files.",
  },
  {
    id: "tsc",
    name: "TypeScript 7",
    role: "Type checking",
    how: "TypeScript 7 is written in Go and ships native binaries on npm, which gofront runs directly.",
  },
  {
    id: "biome",
    name: "Biome",
    role: "Lint and format",
    how: "Biome ships native binaries on npm too; no Node.js wrapper is involved.",
  },
];

function Counter() {
  const [count, setCount] = useState(0);
  return (
    <button
      type="button"
      className="counter"
      onClick={() => setCount((c) => c + 1)}
    >
      Clicked {count} {count === 1 ? "time" : "times"}
    </button>
  );
}

function Home() {
  return (
    <>
      <h1>React, built with Go only</h1>
      <p>
        This page is a React + TypeScript app. Its dependencies were installed,
        and the page was bundled, by <code>go tool gofront</code>. The CI that
        deployed it set up Go and nothing else.
      </p>
      <Counter />
    </>
  );
}

function Stack() {
  return (
    <>
      <h1>The stack</h1>
      <ul className="tools">
        {tools.map((t) => (
          <li key={t.id}>
            <Link href={`/stack/${t.id}`}>{t.name}</Link>{" "}
            <span className="role">{t.role}</span>
          </li>
        ))}
      </ul>
      <p className="hint">
        Each link is a client-side route. Reload on one of them: GitHub Pages
        serves the 404.html that <code>gofront build --spa-fallback</code>{" "}
        wrote, and the router takes over.
      </p>
    </>
  );
}

function ToolPage() {
  const { id } = useParams<{ id: string }>();
  const tool = tools.find((t) => t.id === id);
  if (!tool) return <NotFound />;
  return (
    <>
      <h1>{tool.name}</h1>
      <p className="role">{tool.role}</p>
      <p>{tool.how}</p>
      <Link href="/stack">Back to the stack</Link>
    </>
  );
}

function NotFound() {
  return (
    <>
      <h1>Not found</h1>
      <Link href="/">Go home</Link>
    </>
  );
}

// wouter wants the base without the trailing slash.
const base = import.meta.env.BASE_URL.replace(/\/$/, "");

export function App() {
  const commit = import.meta.env.GOFRONT_PUBLIC_COMMIT;
  return (
    <Router base={base}>
      <header>
        <nav>
          <Link href="/">Home</Link>
          <Link href="/stack">Stack</Link>
        </nav>
      </header>
      <main>
        <Switch>
          <Route path="/" component={Home} />
          <Route path="/stack" component={Stack} />
          <Route path="/stack/:id" component={ToolPage} />
          <Route component={NotFound} />
        </Switch>
      </main>
      <footer>
        Built by gofront{commit ? ` from ${commit.slice(0, 7)}` : ""} ·{" "}
        <a href="https://github.com/eukarya-inc/gofront">Source</a>
      </footer>
    </Router>
  );
}
