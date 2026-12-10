import { afterEach, expect, test, vi } from "gofront:test";

afterEach(() => {
  vi.useRealTimers();
});

test("timeouts and intervals fire as the clock moves", () => {
  vi.useFakeTimers({ now: new Date("2026-01-02T03:04:05Z") });
  const calls: string[] = [];
  setTimeout(() => calls.push("t100"), 100);
  const id = setInterval(() => calls.push(`i${Date.now() % 1000}`), 40);
  expect(vi.getTimerCount()).toBe(2);
  vi.advanceTimersByTime(99);
  expect(calls).toEqual(["i40", "i80"]);
  vi.advanceTimersByTime(1);
  expect(calls).toEqual(["i40", "i80", "t100"]);
  clearInterval(id);
  expect(vi.getTimerCount()).toBe(0);
  expect(new Date().toISOString()).toBe("2026-01-02T03:04:05.100Z");
  expect(new Date() instanceof Date).toBe(true);
});

test("runAllTimers, pending timers and a timer loop", () => {
  vi.useFakeTimers();
  const calls: number[] = [];
  setTimeout(() => {
    calls.push(1);
    setTimeout(() => calls.push(2), 10);
  }, 10);
  vi.runOnlyPendingTimers();
  expect(calls).toEqual([1]);
  vi.runAllTimers();
  expect(calls).toEqual([1, 2]);
  const loop = () => setTimeout(loop, 0);
  loop();
  expect(() => vi.runAllTimers()).toThrow("timer loop");
  vi.clearAllTimers();
});

test("async advance lets promises settle", async () => {
  vi.useFakeTimers();
  const steps: string[] = [];
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  (async () => {
    await sleep(10);
    steps.push("a");
    await sleep(10);
    steps.push("b");
  })();
  await vi.advanceTimersByTimeAsync(20);
  expect(steps).toEqual(["a", "b"]);
});

test("waitFor moves fake timers and the runner keeps its own", async () => {
  vi.useFakeTimers();
  let done = false;
  setTimeout(() => {
    done = true;
  }, 500);
  await vi.waitFor(() => expect(done).toBe(true));
});

test("setSystemTime without fake timers stops Date", () => {
  vi.setSystemTime("2030-05-06T00:00:00Z");
  expect(Date.now()).toBe(Date.parse("2030-05-06T00:00:00Z"));
  expect(vi.getMockedSystemTime()?.getUTCFullYear()).toBe(2030);
  vi.useRealTimers();
  expect(new Date().getUTCFullYear()).toBeLessThan(2030);
});

test("setSystemTime keeps timers as far off as they were", () => {
  vi.useFakeTimers();
  const calls: string[] = [];
  setTimeout(() => calls.push("t"), 1000);
  vi.setSystemTime(new Date(2020, 0, 1));
  vi.advanceTimersByTime(1000);
  expect(calls).toEqual(["t"]);
});

test("async advance sees timers set after a promise", async () => {
  vi.useFakeTimers();
  let done = false;
  (async () => {
    await Promise.resolve();
    await new Promise((r) => setTimeout(r, 1000));
    done = true;
  })();
  await vi.advanceTimersByTimeAsync(1000);
  expect(done).toBe(true);
});

test("long advances, throwing timers and pending intervals", () => {
  vi.useFakeTimers();
  let frames = 0;
  const id = setInterval(() => frames++, 16);
  vi.advanceTimersByTime(180_000);
  expect(frames).toBe(11250);
  clearInterval(id);

  const calls: string[] = [];
  setTimeout(() => {
    throw new Error("boom");
  }, 10);
  setTimeout(() => calls.push("after"), 20);
  expect(() => vi.advanceTimersByTime(30)).toThrow("boom");
  expect(calls).toEqual(["after"]);

  let ticks = 0;
  setInterval(() => ticks++, 10);
  setTimeout(() => {}, 100);
  vi.runOnlyPendingTimers();
  expect(ticks).toBe(10);
  vi.clearAllTimers();
});

test("Date can be subclassed while faked", () => {
  vi.useFakeTimers({ now: 0 });
  class Day extends Date {
    iso() {
      return this.toISOString().slice(0, 10);
    }
  }
  const d = new Day();
  expect(d instanceof Day).toBe(true);
  expect(d.iso()).toBe("1970-01-01");
});

test("real timers set before faking are cleared for real", async () => {
  let fired = false;
  const id = setTimeout(() => {
    fired = true;
  }, 20);
  vi.useFakeTimers();
  clearTimeout(id);
  vi.useRealTimers();
  await new Promise((r) => setTimeout(r, 50));
  expect(fired).toBe(false);
});
