// Types for "gofront:test", the module that unit tests import. gofront test
// runs each *.test.ts(x) file in its own page of headless Chrome. gofront
// install writes this file; do not edit it.

declare module "gofront:test" {
  type Awaitable<T> = T | Promise<T>;
  type TestFn = () => Awaitable<unknown>;

  interface TestAPI {
    /** Defines a test. The timeout is in milliseconds (5000 by default). */
    (name: string, fn: TestFn, timeout?: number): void;
    skip(name: string, fn?: TestFn, timeout?: number): void;
    /** With an .only in a file, only the tests marked only run. */
    only(name: string, fn: TestFn, timeout?: number): void;
    todo(name: string): void;
  }

  interface DescribeAPI {
    (name: string, fn: () => void): void;
    skip(name: string, fn: () => void): void;
    only(name: string, fn: () => void): void;
  }

  export const test: TestAPI;
  export const it: TestAPI;
  export const describe: DescribeAPI;
  type Cleanup = () => Awaitable<unknown>;
  /** A function that fn returns runs after the suite's tests. The timeout is 10000 ms by default. */
  export function beforeAll(
    fn: () => Awaitable<unknown>,
    timeout?: number,
  ): void;
  export function afterAll(
    fn: () => Awaitable<unknown>,
    timeout?: number,
  ): void;
  /** A function that fn returns runs after the test, as an afterEach. */
  export function beforeEach(
    fn: () => Awaitable<Cleanup | unknown>,
    timeout?: number,
  ): void;
  export function afterEach(
    fn: () => Awaitable<unknown>,
    timeout?: number,
  ): void;

  interface Matchers {
    toBe(expected: unknown): void;
    toEqual(expected: unknown): void;
    toStrictEqual(expected: unknown): void;
    toBeTruthy(): void;
    toBeFalsy(): void;
    toBeNull(): void;
    toBeUndefined(): void;
    toBeDefined(): void;
    toBeNaN(): void;
    toBeGreaterThan(n: number | bigint): void;
    toBeGreaterThanOrEqual(n: number | bigint): void;
    toBeLessThan(n: number | bigint): void;
    toBeLessThanOrEqual(n: number | bigint): void;
    toBeCloseTo(n: number, digits?: number): void;
    // biome-ignore lint/suspicious/noExplicitAny: any constructor
    toBeInstanceOf(c: abstract new (...args: any[]) => unknown): void;
    toBeTypeOf(
      type:
        | "string"
        | "number"
        | "bigint"
        | "boolean"
        | "symbol"
        | "undefined"
        | "object"
        | "function",
    ): void;
    /** An item of an array or iterable, a substring, a class of an element, or a descendant node. */
    toContain(item: unknown): void;
    toContainEqual(item: unknown): void;
    toHaveLength(n: number): void;
    toHaveProperty(path: string | string[], value?: unknown): void;
    toMatch(pattern: string | RegExp): void;
    toMatchObject(subset: object): void;
    toThrow(
      expected?: string | RegExp | Error | (new (...args: never[]) => Error),
    ): void;
    toThrowError(
      expected?: string | RegExp | Error | (new (...args: never[]) => Error),
    ): void;
    toHaveBeenCalled(): void;
    toHaveBeenCalledTimes(n: number): void;
    toHaveBeenCalledWith(...args: unknown[]): void;
    toHaveBeenLastCalledWith(...args: unknown[]): void;
    toHaveReturnedWith(value: unknown): void;
    toBeCalled(): void;
    toBeCalledTimes(n: number): void;
    toBeCalledWith(...args: unknown[]): void;
  }

  type AsyncMatchers = {
    [K in keyof Matchers]: (...args: Parameters<Matchers[K]>) => Promise<void>;
  };

  interface Assertion extends Matchers {
    not: Matchers;
    /** Awaits the promise, then matches its value. */
    resolves: AsyncMatchers & { not: AsyncMatchers };
    /** Awaits the promise, then matches its rejection reason. */
    rejects: AsyncMatchers & { not: AsyncMatchers };
  }

  interface Asymmetric {
    toString(): string;
  }

  interface ExpectAPI {
    (actual: unknown): Assertion;
    anything(): Asymmetric;
    // biome-ignore lint/suspicious/noExplicitAny: any constructor
    any(c: abstract new (...args: any[]) => unknown): Asymmetric;
    stringContaining(s: string): Asymmetric;
    stringMatching(pattern: string | RegExp): Asymmetric;
    objectContaining(subset: object): Asymmetric;
    arrayContaining(items: unknown[]): Asymmetric;
  }

  export const expect: ExpectAPI;

  // biome-ignore lint/suspicious/noExplicitAny: any function
  type Procedure = (...args: any[]) => any;

  interface MockResult<T> {
    type: "return" | "throw";
    value: T;
  }

  interface Mock<T extends Procedure = Procedure> {
    (...args: Parameters<T>): ReturnType<T>;
    mock: {
      calls: Parameters<T>[];
      results: MockResult<ReturnType<T>>[];
      instances: unknown[];
      lastCall: Parameters<T> | undefined;
    };
    getMockImplementation(): T | undefined;
    mockImplementation(fn: T): this;
    mockImplementationOnce(fn: T): this;
    mockReturnValue(value: ReturnType<T>): this;
    mockReturnValueOnce(value: ReturnType<T>): this;
    mockResolvedValue(value: Awaited<ReturnType<T>>): this;
    mockResolvedValueOnce(value: Awaited<ReturnType<T>>): this;
    mockRejectedValue(reason: unknown): this;
    mockRejectedValueOnce(reason: unknown): this;
    mockClear(): this;
    mockReset(): this;
    mockRestore(): void;
  }

  type DeepMocked<T> = {
    [K in keyof T]: T[K] extends Procedure ? Mock<T[K]> : DeepMocked<T[K]>;
  };

  type Methods<O> = {
    [K in keyof O]-?: O[K] extends Procedure ? K : never;
  }[keyof O];

  export const vi: VI;

  interface VI {
    fn<T extends Procedure = Procedure>(impl?: T): Mock<T>;
    /** Replaces obj[key] with a mock that calls the original, until mockRestore or restoreAllMocks. */
    spyOn<O extends object, K extends Methods<O>>(
      obj: O,
      key: K,
    ): O[K] extends Procedure ? Mock<O[K]> : never;
    isMockFunction(fn: unknown): fn is Mock;
    /**
     * Replaces setTimeout, setInterval, their clear functions and Date with
     * a clock that moves only when the test moves it (advanceTimersByTime,
     * runAllTimers and the like). requestAnimationFrame, queueMicrotask and
     * performance stay real. now sets the clock's start.
     */
    useFakeTimers(options?: { now?: number | Date }): VI;
    useRealTimers(): VI;
    isFakeTimers(): boolean;
    /** Moves the clock on by ms, firing the timers due on the way. */
    advanceTimersByTime(ms: number): VI;
    /** As advanceTimersByTime, letting promises settle after each timer. */
    advanceTimersByTimeAsync(ms: number): Promise<VI>;
    advanceTimersToNextTimer(steps?: number): VI;
    /** Fires timers until there are none left (10000 at most). */
    runAllTimers(): VI;
    runAllTimersAsync(): Promise<VI>;
    /** Fires the timers there are now, but not those they set. */
    runOnlyPendingTimers(): VI;
    clearAllTimers(): VI;
    getTimerCount(): number;
    /** Sets the clock's time without firing timers; without fake timers, makes Date stand at it. */
    setSystemTime(time: number | string | Date): VI;
    getMockedSystemTime(): Date | null;
    getRealSystemTime(): number;
    restoreAllMocks(): void;
    /**
     * Replaces the module at path, for every import of it in the test's
     * bundle, with the object factory returns; without a factory, with its
     * exports, functions (also class methods and those of plain objects)
     * made vi.fn(). Write it at the start of a line at the top level of the
     * file: it runs before the file's imports, so the factory can use only
     * what vi.hoisted declares, and the real module through importOriginal.
     */
    mock(
      path: string,
      factory?: (
        importOriginal: <M = Record<string, unknown>>() => Promise<M>,
      ) => Awaitable<object>,
    ): void;
    /** Runs fn before the file's imports, with the mocks; write it as `const x = vi.hoisted(...)` at the top level. */
    hoisted<T>(fn: () => T): T;
    /** Gives a value of a mocked module the types of a mock. */
    mocked<T>(item: T): T extends Procedure ? Mock<T> : DeepMocked<T>;
    /** Calls fn until it neither throws nor rejects, for up to timeout ms (1000 by default). */
    waitFor<T>(
      fn: () => Awaitable<T>,
      options?: number | { timeout?: number; interval?: number },
    ): Promise<T>;
  }

  /**
   * Real input, sent by gofront through Chrome DevTools Protocol, as a user
   * would give it. Each action scrolls the element into view, acts at its
   * center, and waits a frame for what follows (a React render, say).
   */
  export const userEvent: {
    click(el: Element): Promise<void>;
    dblClick(el: Element): Promise<void>;
    hover(el: Element): Promise<void>;
    /** Clicks the element and types the text after what it holds. Keys go in braces: {Enter}, {Tab}, {Backspace}, {ArrowLeft}; a doubled opening brace types one. */
    type(el: Element, text: string): Promise<void>;
    /** Deletes the text of an input, textarea or editable element. */
    clear(el: Element): Promise<void>;
    /** Types the text, with keys in braces as for type, into whatever has the focus. */
    keyboard(text: string): Promise<void>;
  };
}
