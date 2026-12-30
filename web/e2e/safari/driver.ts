/** As much of WebDriver (https://www.w3.org/TR/webdriver2/) as safari.ts needs, spoken with the safaridriver of the Mac. */

const reference = "element-6066-11e4-a52e-4f735466cecf";

export type Element = { [reference]: string };

export const keys = { tab: "\uE004", enter: "\uE007", escape: "\uE00C", shift: "\uE008", option: "\uE00A" };

export async function drive(port: number, wanted: object) {
  const driver = Bun.spawn(["safaridriver", "--port", String(port)], { stdout: "inherit", stderr: "inherit" });
  let base = `http://127.0.0.1:${port}`;

  async function call<T>(method: string, path: string, body?: object): Promise<T> {
    const answer = await fetch(base + path, {
      method,
      body: body ? JSON.stringify(body) : undefined,
      headers: { "Content-Type": "application/json" },
      signal: AbortSignal.timeout(180_000),
    });
    const { value } = (await answer.json()) as { value: T & { error?: string; message?: string } };
    if (!answer.ok) {
      throw new Error(`${method} ${path}: ${value.error}: ${value.message}`);
    }
    return value;
  }

  const isUp = () =>
    fetch(`${base}/status`, { signal: AbortSignal.timeout(20_000) }).then(
      (answer) => answer.ok,
      () => false,
    );
  // The computer is busy with the phone that has just started, and does everything else slowly then.
  for (const end = Date.now() + 180_000; !(await isUp()); await Bun.sleep(200)) {
    if (Date.now() > end) {
      throw new Error("safaridriver does not start");
    }
  }

  const begin = () => call<{ sessionId: string; capabilities: Record<string, unknown> }>("POST", "/session", { capabilities: { alwaysMatch: wanted } });
  // A phone that has just started can take longer to open Safari than the driver waits.
  const { sessionId, capabilities } = await begin().catch(begin).catch(begin);
  base += `/session/${sessionId}`;

  const press = (all: string[]) =>
    call("POST", "/actions", {
      actions: [
        {
          type: "key",
          id: "keyboard",
          actions: [...all.map((value) => ({ type: "keyDown", value })), ...[...all].reverse().map((value) => ({ type: "keyUp", value }))],
        },
      ],
    });

  return {
    capabilities,
    go: (url: string) => call("POST", "/url", { url }),
    /** Runs a function in the page. It sees nothing of this file. */
    run: <T, A extends unknown[]>(work: (...given: A) => T, ...given: A) =>
      call<Awaited<T>>("POST", "/execute/sync", { script: `return (${work.toString()})(...arguments)`, args: given }),
    source: (text: string) => call("POST", "/execute/sync", { script: text, args: [] }),
    click: (element: Element) => call("POST", `/element/${element[reference]}/click`, {}),
    type: (element: Element, text: string) => call("POST", `/element/${element[reference]}/value`, { text }),
    press,
    /** What is to be seen of the page, as a PNG. */
    picture: async () => Buffer.from(await call<string>("GET", "/screenshot"), "base64"),
    size: (width: number, height: number) => call("POST", "/window/rect", { x: 0, y: 0, width, height }),
    async end() {
      await call("DELETE", "").catch(() => {});
      driver.kill();
    },
  };
}
