import { describe, expect, it } from "vitest";
import { baseAddress, claudeCode, claudeDesktop, codex, curl, cursor, environment, headerLines, sshCommand, vsCode } from "./clientSettings";

const key = "rgk_whole";
const base = "https://redgres.example.com";

describe("the settings of the clients", () => {
  it("hold no key where the client can read it from the environment", () => {
    for (const text of [claudeCode("unix", "domain", base), cursor("domain", base), vsCode("domain", base), codex("domain", base)]) {
      expect(text).toContain("REDGRES_API_KEY");
      expect(text).toContain(`${base}/mcp`);
      expect(text).toContain("CF-Access-Client-Id");
      expect(text).toContain("CF-Access-Client-Secret");
      expect(text).not.toMatch(/rgk_|YOUR_/);
    }
  });

  it("name the service token only for the domain", () => {
    const local = "http://127.0.0.1:8790";
    for (const text of [
      claudeCode("windows", "ssh", local),
      claudeDesktop("ssh", local, key),
      cursor("ssh", local),
      vsCode("ssh", local),
      codex("ssh", local),
      environment("unix", "ssh"),
      environment("windows", "ssh"),
      headerLines("ssh", key),
      curl("unix", "ssh", local, { method: "GET", path: "/api/v1/status" }),
    ]) {
      expect(text).not.toMatch(/CF-Access|ACCESS_ID|CLIENT_ID/);
    }
  });

  it("ask for the values, because a command stays in the history of the shell", () => {
    for (const system of ["unix", "windows"] as const) {
      expect(environment(system, "domain")).toMatch(/REDGRES_API_KEY.*REDGRES_ACCESS_ID.*REDGRES_ACCESS_SECRET/);
      expect(environment(system, "ssh") + environment(system, "domain")).not.toMatch(/YOUR_/);
    }
    // Every new shell runs the file, so a quote in the answer must not end the value.
    expect(environment("unix", "ssh")).toContain("tr -cd A-Za-z0-9._-");
    // What is pasted after the question would be taken for the answer.
    expect(environment("windows", "ssh")).toBe('[Environment]::SetEnvironmentVariable("REDGRES_API_KEY", (Read-Host "Key"), "User")');
    expect(environment("windows", "domain")).not.toContain("\n");
    expect(
      environment("unix", "domain")
        .split("\n")
        .map((line) => line.includes("read -r value")),
    ).toEqual([false, true]);
  });

  it("write each variable as the client reads it", () => {
    expect(JSON.parse(cursor("domain", base)).mcpServers.redgres.headers.Authorization).toBe("Bearer ${env:REDGRES_API_KEY}");
    expect(JSON.parse(vsCode("domain", base)).mcpServers.redgres).toMatchObject({
      type: "http",
      headers: { Authorization: "Bearer ${REDGRES_API_KEY}" },
      tools: ["*"],
    });
    expect(codex("domain", base)).toContain('bearer_token_env_var = "REDGRES_API_KEY"');
    // Single quotes, or the shell would fill in the variable and the key would end up in the settings.
    expect(claudeCode("unix", "domain", base)).toContain("'Authorization: Bearer ${REDGRES_API_KEY}'");
  });

  it("give Claude Desktop the key without a space in any argument", () => {
    const server = JSON.parse(claudeDesktop("domain", base, key)).mcpServers.redgres;
    expect(server.env.REDGRES_AUTH).toBe(`Bearer ${key}`);
    expect(server.args.filter((argument: string) => argument.includes(" "))).toEqual([]);
    expect(server.args).toContain("Authorization:${REDGRES_AUTH}");
  });

  it("continue a command as the shell of the system does", () => {
    expect(claudeCode("unix", "ssh", base).split("\n")[0]).toMatch(/ \\$/);
    expect(claudeCode("windows", "ssh", base).split("\n")[0]).toMatch(/ `$/);
    // Windows PowerShell 5.1 would send {name:a b} from an argument.
    const post = curl("windows", "ssh", base, { method: "POST", path: "/x", body: { name: "a b" } }).split("\n");
    // Without this line PowerShell of Windows turns \u00fc into ? on the way to curl.
    expect(post[0]).toBe("[Console]::InputEncoding = $OutputEncoding = New-Object System.Text.UTF8Encoding $false");
    expect(post[1]).toBe(`'{"name":"a b"}' | curl.exe -sS -X POST \``);
    expect(post.at(-1)).toBe(`  -d "@-"`);
    expect(curl("windows", "ssh", base, { method: "GET", path: "/x" })).toMatch(/^curl\.exe .*\n.*\n.*\$env:REDGRES_API_KEY"$/);
  });

  it("keep the port the server listens on", () => {
    const endpoint = { https: null, loopback: "http://127.0.0.1:9000" };
    expect(sshCommand(endpoint)).toBe("ssh -N -L 9000:127.0.0.1:9000 root@SERVER");
    expect(sshCommand(endpoint, "203.0.113.5")).toMatch(/root@203\.0\.113\.5$/);
    expect(baseAddress("domain", { ...endpoint, https: base })).toBe(base);
    expect(baseAddress("ssh", { ...endpoint, https: base })).toBe("http://127.0.0.1:9000");
  });
});
