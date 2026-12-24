import { useId, useState, type ReactNode } from "react";
import type { ApiEndpoint } from "../../api/apiKeys";
import type { SectionId } from "../../nav";
import { CopyBlock } from "../docs/CommandLine";
import {
  baseAddress,
  claudeCode,
  claudeDesktop,
  clients,
  codex,
  curl,
  cursor,
  environment,
  valuesFile,
  headerLines,
  noKey,
  sshCommand,
  thisSystem,
  vsCode,
  type ClientId,
  type System,
  type Way,
} from "./clientSettings";

const ways: { id: Way; label: string; about: string }[] = [
  {
    id: "domain",
    label: "Through the domain",
    about: "Works from any computer. Cloudflare Access stands before the console, so the client also shows it a service token.",
  },
  {
    id: "ssh",
    label: "Through SSH",
    about: "Needs no domain. It works on the computer where you open the SSH connection, for as long as that stays open.",
  },
];

const systems: { id: System; label: string }[] = [
  { id: "unix", label: "macOS or Linux" },
  { id: "windows", label: "Windows" },
];

type ConnectProps = {
  endpoint: ApiEndpoint;
  /** The key that was just made. Settings are copied with it, and the page shows only its first characters. */
  made: { prefix: string; secret: string } | null;
  onCopied: () => void;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

function Step({ title, children }: { title: string; children: ReactNode }) {
  return (
    <li>
      <h4>{title}</h4>
      {children}
    </li>
  );
}

export default function Connect({ endpoint, made, onCopied, onNavigate, onSelectArticle }: ConnectProps) {
  const id = useId();
  const [way, setWay] = useState<Way>(endpoint.https ? "domain" : "ssh");
  const [client, setClient] = useState<ClientId>("claude-code");
  const [system, setSystem] = useState<System>(thisSystem);
  const base = baseAddress(way, endpoint);
  const label = clients.find((item) => item.id === client)?.label ?? "";

  /** A setting with the key in it. `text` writes the setting around a key. */
  function withKey(name: string, text: (key: string) => string) {
    return made ? (
      <CopyBlock
        name={name}
        text={text(`${made.prefix}…`)}
        secret={{ text: text(made.secret), action: "Copy with key", onCopied }}
      />
    ) : (
      <CopyBlock name={name} text={text(noKey)} />
    );
  }

  /** The settings file of a client, in the home folder of the owner. */
  const home = (path: string) =>
    system === "windows" ? `%USERPROFILE%\\${path.replaceAll("/", "\\")}` : `~/${path}`;
  const intoFile = (path: string) => (
    <p>
      Put this into <code>{home(path)}</code>. Make the file if it is not there. If it has servers already, add only the part
      named redgres.
    </p>
  );
  const inTerminal = client === "claude-code" || client === "codex";
  const fill = [
    ...(made ? [] : ["your key"]),
    ...(way === "domain" ? ["the two values of the service token"] : []),
  ].join(" and ");
  const fillIn = fill ? ` Put in ${fill}.` : "";

  const keepKey = (
    <Step title="Give this computer the key">
      <p>
        Run this once in {system === "windows" ? "PowerShell" : "a terminal"}. It asks for the key
        {way === "domain"
          ? " and for the two values of the service token, so that they do not stay in the history of your commands, and keeps them"
          : ", so that it does not stay in the history of your commands, and keeps it"}{" "}
        {system === "windows" ? (
          "for your Windows user"
        ) : (
          <>
            in <code>{valuesFile}</code>, a file that only you can read
          </>
        )}
        . {made ? "Then copy the key above and paste it there." : "Paste your key there."}
      </p>
      <CopyBlock name="Command that asks for the key" text={environment(system, way)} />
      <p>
        {system === "windows"
          ? client === "script" || inTerminal
            ? "Then close PowerShell and your editor, open them again, and go on there."
            : `Then close ${label} and open it again.`
          : client === "script" || inTerminal
            ? "Then open a new terminal and go on there."
            : `Then open a new terminal and start ${label} from it.`}
      </p>
    </Step>
  );

  const steps: Record<ClientId, ReactNode> = {
    "claude-code": (
      <>
        {keepKey}
        <Step title="Add Redgres to Claude Code">
          <CopyBlock name="Add Redgres to Claude Code" text={claudeCode(system, way, base)} />
        </Step>
        <Step title="Try it">
          <p>
            Type <code>/mcp</code> in Claude Code: redgres must say connected. Then ask: Is my Redgres server healthy?
          </p>
        </Step>
      </>
    ),
    "claude-desktop": (
      <>
        <Step title="Install Node.js">
          <p>
            Claude Desktop adds no headers of its own. The small program mcp-remote does that, and it needs{" "}
            <a href="https://nodejs.org/en/download" target="_blank" rel="noreferrer">
              Node.js
            </a>{" "}
            18 or newer.
          </p>
        </Step>
        <Step title="Add Redgres to the settings">
          <p>
            In Claude Desktop open Settings, Developer, Edit Config. Put this into the file it shows,{" "}
            <code>claude_desktop_config.json</code>.{fillIn} If the file has servers already, add only the part named redgres.
          </p>
          {withKey("Settings for Claude Desktop", (key) => claudeDesktop(way, base, key))}
          <p>This file holds the key, so do not share it.</p>
        </Step>
        <Step title="Try it">
          <p>Quit Claude Desktop and open it again. Then ask: Is my Redgres server healthy?</p>
        </Step>
      </>
    ),
    cursor: (
      <>
        {keepKey}
        <Step title="Add Redgres to Cursor">
          {intoFile(".cursor/mcp.json")}
          <CopyBlock name="Settings for Cursor" text={cursor(way, base)} />
        </Step>
        <Step title="Try it">
          <p>Ask the agent: Is my Redgres server healthy? It asks you before it uses a tool.</p>
        </Step>
      </>
    ),
    vscode: (
      <>
        {keepKey}
        <Step title="Add Redgres to VS Code">
          {intoFile(".copilot/mcp-config.json")}
          <CopyBlock name="Settings for VS Code" text={vsCode(way, base)} />
        </Step>
        <Step title="Try it">
          <p>
            Run the command Chat: Open Customizations and look under MCP Servers. Then ask in the chat: Is my Redgres server
            healthy?
          </p>
        </Step>
      </>
    ),
    codex: (
      <>
        {keepKey}
        <Step title="Add Redgres to Codex">
          <p>
            Add these lines at the end of <code>{home(".codex/config.toml")}</code>. Make the file if it is not there.
          </p>
          <CopyBlock name="Settings for Codex" text={codex(way, base)} />
        </Step>
        <Step title="Try it">
          <p>
            Type <code>/mcp</code> in Codex: redgres must be in the list. Then ask: Is my Redgres server healthy?
          </p>
        </Step>
      </>
    ),
    other: (
      <>
        <Step title="Give it the address">
          <p>The client must speak MCP over HTTP, which some call Streamable HTTP.</p>
          <CopyBlock name="Address of the MCP server" text={`${base}/mcp`} />
        </Step>
        <Step title="Give it the headers">
          <p>A header is a line that goes with every request.{fillIn}</p>
          {withKey("Headers", (key) => headerLines(way, key))}
          <p>
            A client that can only sign in with OAuth, such as the chat on the web site of an assistant, cannot connect.
          </p>
        </Step>
        <Step title="Try it">
          <p>Ask: Is my Redgres server healthy?</p>
        </Step>
      </>
    ),
    script: (
      <>
        {keepKey}
        <Step title="Make a first call">
          <p>It answers with the state of the services.</p>
          <CopyBlock name="First call" text={curl(system, way, base, { method: "GET", path: "/api/v1/status" })} />
        </Step>
        <Step title="Find the other calls">
          <p>
            The{" "}
            <button type="button" className="doc-link" onClick={() => onNavigate("api-reference")}>
              Reference
            </button>{" "}
            has every call, with an example for each.
          </p>
        </Step>
      </>
    ),
  };
  const noDomain = way === "domain" && endpoint.https === null;

  return (
    <section className="api-section connect" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`}>Connect</h2>
      <p className="connect-intro">
        An assistant connects through MCP, the common way to give assistants tools. A script calls the API.
      </p>
      <div className="connect-choices">
        <fieldset className="segmented" aria-describedby={`${id}-way`}>
          <legend className="visually-hidden">Way to the server</legend>
          {ways.map((item) => (
            <label key={item.id}>
              <input type="radio" name={`${id}-way`} checked={way === item.id} onChange={() => setWay(item.id)} />
              {item.label}
            </label>
          ))}
        </fieldset>
        <p id={`${id}-way`} className="muted-copy">
          {ways.find((item) => item.id === way)?.about}
        </p>
      </div>
      {noDomain ? (
        <div className="connect-missing">
          <p>No domain is connected to this server yet, so this way has no address. Connect one first, or use SSH.</p>
          <button type="button" className="text-button" onClick={() => onNavigate("domain")}>
            Go to Domain &amp; Network
          </button>
        </div>
      ) : (
        <div className="connect-layout">
          <ul className="connect-clients" aria-label="Client">
            {clients.map((item) => (
              <li key={item.id}>
                <button
                  type="button"
                  className="log-source"
                  aria-current={item.id === client || undefined}
                  onClick={() => setClient(item.id)}
                >
                  {item.label}
                </button>
              </li>
            ))}
          </ul>
          <div className="field-stack connect-client">
            <label htmlFor={`${id}-client`}>Client</label>
            <select id={`${id}-client`} value={client} onChange={(event) => setClient(event.target.value as ClientId)}>
              {clients.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </select>
          </div>
          <div className="connect-steps">
            <div className="connect-head">
              <h3>{label}</h3>
              {client === "claude-desktop" || client === "other" ? null : (
                <fieldset className="segmented">
                  <legend className="visually-hidden">System of your computer</legend>
                  {systems.map((item) => (
                    <label key={item.id}>
                      <input
                        type="radio"
                        name={`${id}-system`}
                        checked={system === item.id}
                        onChange={() => setSystem(item.id)}
                      />
                      {item.label}
                    </label>
                  ))}
                </fieldset>
              )}
            </div>
            <ol>
              {way === "domain" ? <ServiceToken /> : <Ssh endpoint={endpoint} system={system} />}
              {steps[client]}
            </ol>
            <p className="muted-copy">
              It does not connect?{" "}
              <button
                type="button"
                className="doc-link"
                onClick={() => onSelectArticle(client === "script" ? "api-scripts" : "api-assistants")}
              >
                Read what to check
              </button>
            </p>
          </div>
        </div>
      )}
    </section>
  );
}

/** Cloudflare Access asks people for a sign-in. A program shows it this pair of values instead. */
function ServiceToken() {
  return (
    <Step title="Let the client through Cloudflare Access">
      <p>
        A service token is a pair of values that lets a program through. Make one for each computer, so that you can delete
        one alone. Whoever has it also reaches the sign-in page of this console, so keep it like a password.
      </p>
      <ol className="connect-substeps">
        <li>
          Open{" "}
          <a href="https://one.dash.cloudflare.com/" target="_blank" rel="noreferrer">
            Cloudflare Zero Trust
          </a>
          , then Access controls, Service credentials, Service Tokens. Create one, and copy its Client ID and Client Secret.
          Cloudflare shows the secret once.
        </li>
        <li>
          Under Access controls, Policies, add a policy with the action Service Auth. Include the selector Service Token, and
          choose your token.
        </li>
        <li>
          Under Access controls, Applications, open the application of this console and add that policy. Redgres leaves your
          policy in place when it later changes its own.
        </li>
      </ol>
    </Step>
  );
}

function Ssh({ endpoint, system }: { endpoint: ApiEndpoint; system: System }) {
  return (
    <Step title="Open the connection">
      <p>
        Run this in {system === "windows" ? "PowerShell" : "a terminal"} on the computer of the client, with the IP address of
        your server for SERVER. It can ask whether you trust the server, and for its password. Then it prints nothing more.
        Leave the window open.
      </p>
      <CopyBlock name="SSH command" text={sshCommand(endpoint)} />
      <p>If you opened this console through SSH on that computer, the connection is there already.</p>
    </Step>
  );
}
