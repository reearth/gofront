import { useState } from "react";
import { Link, Route, Switch } from "wouter";

function Counter({ step }: { step: number }) {
	const [count, setCount] = useState(0);
	return (
		<button type="button" onClick={() => setCount((c) => c + step)}>
			count: {count}
		</button>
	);
}

export function App() {
	return (
		<main>
			<nav>
				<Link href="/">Home</Link> | <Link href="/about">About</Link>
			</nav>
			<Switch>
				<Route path="/">
					<h1>Built with Go only</h1>
					<Counter step={1} />
				</Route>
				<Route path="/about">
					<p>React + TypeScript, bundled by esbuild, type-checked by tsc 7.</p>
				</Route>
				<Route>Not found</Route>
			</Switch>
		</main>
	);
}
