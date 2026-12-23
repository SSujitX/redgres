import type { ApiEndpoint } from "../../api/apiKeys";

/**
 * The settings a client needs, as its vendor documented them on 23 December 2026.
 * docs/UX.md lists the pages. Compare again before changing one.
 */
export const clients = [
  { id: "claude-code", label: "Claude Code" },
  { id: "claude-desktop", label: "Claude Desktop" },
  { id: "cursor", label: "Cursor" },
  { id: "vscode", label: "VS Code" },
  { id: "codex", label: "Codex" },
  { id: "other", label: "Another client" },
  { id: "script", label: "A script with curl" },
] as const;

export type ClientId = (typeof clients)[number]["id"];
export type Way = "domain" | "ssh";
export type System = "unix" | "windows";

export const noKey = "YOUR_KEY";
const accessId = "YOUR_CLIENT_ID";
const accessSecret = "YOUR_CLIENT_SECRET";

/** Exact, because it runs on the owner's computer and is given the key. */
const mcpRemote = "mcp-remote@0.19.0";

const vars = { key: "REDGRES_API_KEY", id: "REDGRES_ACCESS_ID", secret: "REDGRES_ACCESS_SECRET" };
const idHeader = "CF-Access-Client-Id";
const secretHeader = "CF-Access-Client-Secret";

/** The port of the console on the server, which the SSH connection brings to the owner's computer. */
function port(endpoint: ApiEndpoint): string {
  return /:(\d+)\/?$/.exec(endpoint.loopback)?.[1] ?? "8790";
}

export function baseAddress(way: Way, endpoint: ApiEndpoint): string {
  return way === "domain" && endpoint.https ? endpoint.https : `http://127.0.0.1:${port(endpoint)}`;
}

export function sshCommand(endpoint: ApiEndpoint, server = "SERVER"): string {
  return `ssh -N -L ${port(endpoint)}:127.0.0.1:${port(endpoint)} root@${server}`;
}

/** The file that holds the values on a Mac or on Linux. */
export const valuesFile = "~/.redgres-env";

/**
 * Puts the key where the settings look for it, so that no settings file holds it. The command asks for each value: what
 * is typed into a command stays in the history of the shell. It is one command, or the last one, because what is pasted
 * after it would be taken for the answer. On a Mac and on Linux every new shell runs the file, so only the characters of a
 * key get into it.
 */
export function environment(system: System, way: Way): string {
  const names = way === "domain" ? [vars.key, vars.id, vars.secret] : [vars.key];
  if (system === "windows") {
    return names.length === 1
      ? `[Environment]::SetEnvironmentVariable("${vars.key}", (Read-Host "Key"), "User")`
      : `${names.map((name) => `"${name}"`).join(", ")} | ForEach-Object { [Environment]::SetEnvironmentVariable($_, (Read-Host $_), "User") }`;
  }
  const start = "~/.${SHELL##*/}rc";
  return [
    `grep -qs redgres-env ${start} || echo '[ -r ${valuesFile} ] && . ${valuesFile}' >> ${start}`,
    `(umask 077; rm -f ${valuesFile}; for name in ${names.join(" ")}; do printf '%s: ' "$name" >&2; read -r value; echo "export $name='$(printf %s "$value" | tr -cd A-Za-z0-9._-)'"; done > ${valuesFile})`,
  ].join("\n");
}

/** `reference` writes the name of a variable as the client expects it. */
function headers(way: Way, reference: (name: string) => string): [string, string][] {
  const key: [string, string] = ["Authorization", `Bearer ${reference(vars.key)}`];
  return way === "domain"
    ? [key, [idHeader, reference(vars.id)], [secretHeader, reference(vars.secret)]]
    : [key];
}

const json = (value: unknown) => JSON.stringify(value, null, 2);

/** One command on several lines, for the shell of the system. */
function onLines(system: System, parts: string[]): string {
  return parts.join(system === "windows" ? " `\n  " : " \\\n  ");
}

export function claudeCode(system: System, way: Way, base: string): string {
  // Single quotes keep the shell from filling in the variables. Claude Code does that itself.
  return onLines(system, [
    `claude mcp add --transport http --scope user redgres ${base}/mcp`,
    ...headers(way, (name) => "${" + name + "}").map(([name, value]) => `--header '${name}: ${value}'`),
  ]);
}

/** Its settings take no headers, so mcp-remote adds them. No argument has a space: npx on Windows would cut there. */
export function claudeDesktop(way: Way, base: string, key: string): string {
  const domain = way === "domain";
  return json({
    mcpServers: {
      redgres: {
        command: "npx",
        args: [
          "-y",
          mcpRemote,
          `${base}/mcp`,
          "--transport",
          "http-only",
          "--no-oauth",
          "--header",
          "Authorization:${REDGRES_AUTH}",
          ...(domain
            ? ["--header", idHeader + ":${" + vars.id + "}", "--header", secretHeader + ":${" + vars.secret + "}"]
            : []),
        ],
        env: {
          REDGRES_AUTH: `Bearer ${key}`,
          ...(domain ? { [vars.id]: accessId, [vars.secret]: accessSecret } : {}),
        },
      },
    },
  });
}

export function cursor(way: Way, base: string): string {
  return json({
    mcpServers: {
      redgres: {
        url: `${base}/mcp`,
        headers: Object.fromEntries(headers(way, (name) => "${env:" + name + "}")),
      },
    },
  });
}

export function vsCode(way: Way, base: string): string {
  return json({
    mcpServers: {
      redgres: {
        type: "http",
        url: `${base}/mcp`,
        headers: Object.fromEntries(headers(way, (name) => "${" + name + "}")),
        tools: ["*"],
      },
    },
  });
}

export function codex(way: Way, base: string): string {
  return [
    "[mcp_servers.redgres]",
    `url = "${base}/mcp"`,
    `bearer_token_env_var = "${vars.key}"`,
    ...(way === "domain"
      ? [
          "",
          "[mcp_servers.redgres.env_http_headers]",
          `${idHeader} = "${vars.id}"`,
          `${secretHeader} = "${vars.secret}"`,
        ]
      : []),
  ].join("\n");
}

export function headerLines(way: Way, key: string): string {
  return [
    `Authorization: Bearer ${key}`,
    ...(way === "domain" ? [`${idHeader}: ${accessId}`, `${secretHeader}: ${accessSecret}`] : []),
  ].join("\n");
}

/**
 * PowerShell of Windows sends a letter such as \u00fc as ? to a program, or puts three bytes before the text that no JSON
 * may have. Which of the two depends on the window. With this line it sends UTF-8 and nothing more.
 */
const asUtf8 = "[Console]::InputEncoding = $OutputEncoding = New-Object System.Text.UTF8Encoding $false\n";

export type Call = { method: string; path: string; body?: unknown };

export function curl(system: System, way: Way, base: string, { method, path, body }: Call): string {
  const windows = system === "windows";
  const text = JSON.stringify(body);
  // The PowerShell of Windows takes the quotation marks out of an argument, but not out of what goes through a pipe.
  const pipe = windows && body !== undefined ? `'${text}' | ` : "";
  const before = pipe ? asUtf8 : "";
  return before + onLines(system, [
    `${pipe}${windows ? "curl.exe" : "curl"} -sS${method === "GET" ? "" : ` -X ${method}`}`,
    `"${base}${path}"`,
    ...headers(way, (name) => (windows ? "$env:" : "$") + name).map(([name, value]) => `-H "${name}: ${value}"`),
    ...(body === undefined ? [] : [`-H "Content-Type: application/json"`, pipe ? `-d "@-"` : `-d '${text}'`]),
  ]);
}

export function thisSystem(): System {
  return /^Win/.test(navigator.platform) ? "windows" : "unix";
}
