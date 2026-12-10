import { Events } from "@wailsio/runtime";
import { useEffect, useState } from "react";
import { GreetService } from "../bindings/github.com/eukarya-inc/gofront/examples/desktop";

export function App() {
  const [name, setName] = useState("");
  const [greeting, setGreeting] = useState("");
  const [time, setTime] = useState("");
  // The Go side emits "time" every second.
  useEffect(() => Events.On("time", (event) => setTime(event.data)), []);

  const greet = async () => {
    setGreeting(await GreetService.Greet(name || "you"));
  };
  return (
    <main>
      <h1>desktop</h1>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void greet();
        }}
      >
        <input
          aria-label="Your name"
          placeholder="Your name"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />{" "}
        <button type="submit">Greet</button>
      </form>
      {greeting && <p className="greeting">{greeting}</p>}
      <p className="muted">{time}</p>
      <p>
        Edit <code>frontend/src/App.tsx</code> or <code>greetservice.go</code>{" "}
        and save: the window reloads by itself.
      </p>
    </main>
  );
}
