import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import CommandLine from "./CommandLine";
import DocsPage from "./DocsPage";
import { logNames } from "../logs/sources";
import { extensionsArticle, groupNames } from "../postgres/extensionText";
import { laravelLine } from "../postgres/urlForm";
import { docArticleIds, docArticles, docGroups, lookupDoc } from "./catalog";
import { commandGroups, commandsFor, filterCommands, lookupCommand, type ServerCommand } from "./commands";
import { rhelCommands } from "./commandsRhel";
import { commandPlace, headingPlace } from "./places";
import { ServerSystemContext, type ServerSystem } from "../../serverSystem";

const systems: ServerSystem[] = ["debian", "rhel"];
const serverCommands = commandsFor("debian");

const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", Object.create(navigator, { clipboard: { value: { writeText } } }));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function show(article: string | null, place: string | null = null, onTryCommand?: (text: string) => void, system: ServerSystem = "debian") {
  const onSelectArticle = vi.fn();
  const onBack = vi.fn();
  const page = (id: string | null, at: string | null, nonce: number) => (
    <ServerSystemContext.Provider value={system}>
      <DocsPage focusArticle={id} focusPlace={at} focusNonce={nonce} onSelectArticle={onSelectArticle} onBack={onBack} onTryCommand={onTryCommand} />
    </ServerSystemContext.Provider>
  );
  const view = render(page(article, place, 0));
  return {
    onSelectArticle,
    onBack,
    go: (id: string | null, at: string | null = null, nonce = 1) => view.rerender(page(id, at, nonce)),
    text: () => screen.getByRole("region", { name: "Article" }),
  };
}

function command(id: string): ServerCommand {
  const found = lookupCommand(id, "debian");
  if (!found) {
    throw new Error(id);
  }
  return found;
}

it("the connections of PostgreSQL that are kept free and those that are left are together all of them", () => {
  const { text } = show("postgres-connect");
  const row = (name: string) =>
    within(within(text()).getByRole("row", { name: new RegExp(`^${name}`) }))
      .getAllByRole("cell")
      .map((cell) => Number(cell.textContent));
  const [all, console, root, left] = ["Together", "Kept free for this console", "Kept free for root", "Left for websites"].map(row);
  expect(left).toEqual([87, 187]);
  expect(all.map((one, size) => one - console[size] - root[size])).toEqual(left);
});

it("whoever is sent to the pooled port hears that some programs lose rows there without a setting", () => {
  const setting = "PHP, Laravel and Go with lib/pq";
  const leads = (inside: Element) => [...inside.querySelectorAll<HTMLElement>("[data-at]")].some((link) => link.dataset.at === setting);
  for (const id of ["postgres-connect", "postgres-databases", "postgres-rows", "postgres-slow", "troubleshooting"]) {
    const advice = [...show(id).text().querySelectorAll("p, li, dt, dd")].filter((part) =>
      /pooled URL is the better|Use the pooled (port|connection)|use the pooled (port|connection)|Start with this one|(through|use) port 6432, and make|connect through port 6432/.test(
        part.textContent ?? "",
      ),
    );
    expect(advice.length, id).toBeGreaterThan(0);
    for (const part of advice) {
      expect(leads(part), `${id}: ${part.textContent}`).toBe(true);
    }
    cleanup();
  }
  // The page of a database has the same line to copy.
  expect(show("postgres-connect").text()).toHaveTextContent(laravelLine);
});

it("the way to another server ends with what the owner has to turn on there again", () => {
  const { text } = show("move-server");
  const steps = within(text())
    .getAllByRole("listitem")
    .map((item) => item.textContent ?? "");
  for (const again of ["alerts", "Copies away from this server", "code at sign-in", "API keys"]) {
    expect(
      steps.some((step) => step.includes(again)),
      again,
    ).toBe(true);
  }
});

describe.each(systems)("the commands on %s", (system) => {
  const serverCommands = commandsFor(system);

  it("have an id of their own, a title of their own and a known group", () => {
    expect(new Set(serverCommands.map((item) => item.id)).size).toBe(serverCommands.length);
    expect(new Set(serverCommands.map((item) => item.title)).size).toBe(serverCommands.length);
    const groups = commandGroups.map((group) => group.id);
    for (const item of serverCommands) {
      expect(item.id).toMatch(/^[a-z0-9]+(-[a-z0-9]+)*$/);
      expect(groups).toContain(item.group);
      expect(item.title.trim()).not.toBe("");
    }
    for (const group of groups) {
      expect(
        serverCommands.some((item) => item.group === group),
        group,
      ).toBe(true);
    }
  });

  it("are typed in a root shell, without sudo and without stray spaces", () => {
    for (const item of serverCommands) {
      expect(item.text, item.id).not.toMatch(/\bsudo\b/);
      expect(item.text, item.id).toBe(item.text.trim());
      expect(item.text, item.id).not.toMatch(/[\u2018\u2019\u201c\u201d\u2013\u2014\u00a0\t\r]/);
    }
  });

  it("name the kind of unit in a pattern, without which systemctl does nothing and says nothing", () => {
    for (const { id, text } of serverCommands) {
      for (const [, pattern = ""] of text.matchAll(/systemctl (?:status|start|stop|restart|reload)[^\n]*?'([^']*\*[^']*)'/g)) {
        expect(pattern, id).toMatch(/\.(service|socket|timer)$/);
      }
    }
    expect(lookupCommand("postgres-restart", system)?.text).toBe(`systemctl restart '${system === "rhel" ? "postgresql-*" : "postgresql@*-main"}.service'`);
  });

  it("never carry a password", () => {
    for (const { id, text } of serverCommands) {
      // A password comes from a file, or a program asks for it.
      for (const [, value = ""] of text.matchAll(/(?:PASSWORD|REDISCLI_AUTH|PASS|TOKEN|SECRET)=(\S*)/g)) {
        expect(value, id).toMatch(/^("\$\(cat|\/)/);
      }
      expect(text, id).not.toMatch(/redis-cli[^|\n]*\s(-a|--pass)\s|:\/\/[^\s/]*:[^\s/]*@|--password[= ]|\bPASSWORD '/i);
    }
  });

  // The owner of a database chooses its search_path and may put operators of its own there. As postgres they would run with every right.
  it("read a database of a website as postgres only with a fixed search_path", () => {
    const reads = serverCommands.filter(({ text }) => /runuser -u postgres -- psql[^\n]*( DATABASE |-d "\$DB")/.test(text) && /\bSELECT\b/.test(text));
    expect(reads.map((item) => item.id)).toEqual(["postgres-give-owner", "extension-uses"]);
    // In the database postgres everybody may create something when the cluster began with version 14 or older.
    const inPostgres = ["postgres-take-over", "postgres-blocked", "postgres-terminate-user"].map(command);
    for (const { id, text } of [...reads, ...inPostgres]) {
      expect(text, id).toMatch(/PGOPTIONS='[^']*-c search_path=pg_catalog\b[^']*' (\\\n {2})?runuser -u postgres -- psql/);
    }
    const examples = show("postgres-move-in", null, undefined, system).text().textContent ?? "";
    expect(examples.match(/runuser -u postgres -- psql -X/g)).toHaveLength(2);
    expect(examples.match(/PGOPTIONS='-c search_path=pg_catalog' (\\\n {2})?runuser -u postgres -- psql -X/g)).toHaveLength(2);
    // A view in the place of a table would run its functions while the administrator counts.
    expect(examples).toMatch(
      /<<'SQL'\nSELECT set_config\(name, 'view', false\) FROM pg_settings WHERE name = 'restrict_nonsystem_relation_kind' \\g \/dev\/null\nSELECT format\(/,
    );
    // Every command of a restore by hand asks in the database postgres. Only to look, the owner needs the names as they are.
    expect(command("restore-name").text).toContain('\nsql() { PGOPTIONS="$PGOPTIONS -c search_path=pg_catalog" runuser -u postgres -- "$PG/psql" ');
    expect(command("restore-look").text).toContain('PGOPTIONS="$PGOPTIONS -c default_transaction_read_only=on" runuser ');
  });

  // With \! psql starts a program, and it runs as root here.
  it("let psql refuse its own commands in SQL that somebody else wrote", () => {
    // pg_dump writes \restrict by itself.
    const foreignSql = serverCommands.filter(({ text }) => /\|\s*(PGOPTIONS='[^']*' \\\n\s*)?psql /.test(text) && !/^(TABLE=NAME\n)?pg_dump /.test(text));
    expect(foreignSql.map((item) => item.id)).toEqual(["move-in-sql", "table-back-without", "table-links-add"]);
    for (const { id, text } of foreignSql) {
      expect(text, id).toMatch(/^K=\$\(od -An -N16 -tx1 \/dev\/urandom/);
      expect(text.indexOf('"\\\\restrict $K"'), id).toBeGreaterThan(0);
      expect(text.indexOf('"\\\\unrestrict $K"'), id).toBeGreaterThan(text.indexOf('"\\\\restrict $K"'));
      expect(text, id).not.toContain("nobody");
    }
    // A \! in a variable runs, too, and a website can have types called regclass and oid.
    const answers = serverCommands.flatMap(({ text }) => (text.includes('-d "$FROM"') ? (text.match(/^.*\\gset$/gm) ?? []) : []));
    expect(answers).toEqual(Array(2).fill("SELECT :'name'::pg_catalog.regclass::pg_catalog.oid AS id \\gset"));
  });

  it("explain every word in capitals that the owner has to replace", () => {
    const placeholders = [
      "NAME",
      "VERSION",
      "PROJECT_USER",
      "DATABASE",
      "FILE",
      "HOSTNAME",
      "ADDRESS",
      "PORT",
      "NUMBER",
      "LINE",
      "PID",
      "MAJOR",
      "SERVER",
      "USER",
      "CONTAINER",
    ];
    for (const { id, text, note } of serverCommands) {
      for (const word of placeholders) {
        // Not SQL, not a shell variable and not a part of a longer name.
        const typed = new RegExp(`(?:[=/@( ]|^)${word}(?=$|[\\s/).'"-])`, "m").test(
          text.replace(/\$\{?[A-Z_]+/g, "").replace(/\b(ALTER|DROP) DATABASE\b|\bPG_VERSION\b/g, ""),
        );
        if (typed) {
          expect(note, `${id}: ${word}`).toContain(word);
        }
      }
    }
  });

  it("are found by every word of a filter, in any order", () => {
    expect(filterCommands("redis restart", system).map((item) => item.id)).toContain("redis-restart");
    expect(filterCommands("  RESTART   Redis ", system).map((item) => item.id)).toContain("redis-restart");
    expect(filterCommands("", system)).toHaveLength(serverCommands.length);
    expect(filterCommands("no-such-command-zzz", system)).toEqual([]);
  });
});

/** What exists only on the other family. */
const foreign: Record<ServerSystem, RegExp> = {
  debian: /\b(dnf|rpm|firewalld|firewall-cmd|AlmaLinux)\b|\/var\/lib\/pgsql|'postgresql-\*/,
  rhel: /\b(apt|apt-get|dpkg|ufw|UFW|Ubuntu|Debian)\b(?!-remove\.sh)|\/var\/lib\/postgresql|postgresql@|auth\.log/,
};

describe("the server's own system", () => {
  it.each(systems)("%s: no article and no command names something of the other family", (system) => {
    for (const article of docArticles) {
      const page = show(article.id, null, undefined, system);
      expect(page.text().textContent, article.id).not.toMatch(foreign[system]);
      cleanup();
    }
  });

  it("changes only commands that there are", () => {
    const ids = serverCommands.map((item) => item.id);
    expect(Object.keys(rhelCommands).filter((id) => !ids.includes(id))).toEqual([]);
  });
});

describe("the versions", () => {
  // The same as in internal/release/release.go. The first one is what a new server gets.
  const majors = ["19", "18", "17"];
  const series = ["8.12", "8.8", "8.2"];

  it("are those of this release", () => {
    const text = show("what-redgres-does").text();
    const rows = within(text)
      .getAllByRole("rowheader")
      .map((cell) => cell.textContent ?? "");
    expect(rows.filter((row) => /^(PostgreSQL|Redis) /.test(row))).toEqual([
      ...majors.map((major) => `PostgreSQL ${major}`),
      ...series.map((name) => `Redis ${name}`),
    ]);
    expect(text).toHaveTextContent(`A new server gets PostgreSQL ${majors[0]} and Redis ${series[0]},`);
  });

  it("open the keys of a backup with the newest Redis, which reads the files of the others", () => {
    expect(command("backup-file-redis").text).toMatch(new RegExp(`:/data redis:${series[0]}\\.\\d+ &&`));
  });

  it("are all named where a command needs one", () => {
    for (const { id, note = "" } of systems.flatMap(commandsFor)) {
      if (note.includes("MAJOR is ")) {
        expect(note, id).toContain("MAJOR is 17, 18 or 19, ");
      }
    }
  });
});

describe("the articles", () => {
  it("each belong to a group and stand in the order of the contents", () => {
    expect(docArticles.map((article) => article.id).sort()).toEqual([...docArticleIds].sort());
    expect(new Set(docArticles.map((article) => article.title)).size).toBe(docArticles.length);
    const order = docArticles.map((article) => docGroups.findIndex((group) => group.id === article.group));
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(new Set(order).size).toBe(docGroups.length);
  });

  it.each(systems.flatMap((system) => docArticles.map((article) => [article.title, system, article] as const)))(
    "%s on %s: has the headings of the catalog, links that lead somewhere, and no name twice",
    (_title, system, article) => {
      const page = show(article.id, null, undefined, system);
      const text = page.text();
      expect(within(text).getByRole("heading", { level: 1 })).toHaveTextContent(article.title);

      const headings = within(text).queryAllByRole("heading", { level: 2 });
      expect(headings.map((heading) => heading.textContent)).toEqual(article.headings);
      const ids = [...text.querySelectorAll("[id]")].map((element) => element.id);
      expect(new Set(ids).size).toBe(ids.length);
      for (const heading of headings) {
        expect(heading.id).toBe(headingPlace(heading.textContent ?? ""));
      }

      for (const link of text.querySelectorAll<HTMLElement>("[data-to]")) {
        const target = lookupDoc(link.dataset.to ?? "");
        expect(target, link.textContent ?? "").toBeDefined();
        if (link.dataset.at) {
          expect(target?.headings).toContain(link.dataset.at);
        }
        fireEvent.click(link);
        expect(page.onSelectArticle).toHaveBeenLastCalledWith(target?.id, link.dataset.at ? headingPlace(link.dataset.at) : undefined);
      }

      // Web pages open beside the console, and cannot reach it.
      for (const link of text.querySelectorAll("a")) {
        expect(link.getAttribute("href")).toMatch(/^https:\/\//);
        expect(link.rel).toContain("noreferrer");
      }

      // The rules of the texts: no long dashes, and no emoji.
      expect(text.textContent).not.toMatch(/[\u2013\u2014]|\p{Extended_Pictographic}/u);
    },
  );

  it("have the words with which the search leads to one of their headings, below that heading", () => {
    for (const article of docArticles.filter((one) => one.below || one.errors)) {
      const text = show(article.id).text();
      for (const [heading, words] of [...Object.entries(article.below ?? {}), ...Object.entries(article.errors ?? {})]) {
        expect(article.headings).toContain(heading);
        let below = "";
        for (let part = text.querySelector(`#${headingPlace(heading)}`)?.nextElementSibling; part && part.tagName !== "H2"; part = part.nextElementSibling) {
          below += `${part.textContent}\n`;
        }
        for (const word of words) {
          expect(below.toLowerCase(), `${heading}: ${word}`).toContain(word.toLowerCase());
        }
      }
      cleanup();
    }
  });

  it("say sudo -i once for those who are not root, and nowhere else sudo", () => {
    for (const article of docArticles) {
      const page = show(article.id);
      expect((page.text().textContent ?? "").replaceAll("sudo -i", ""), article.id).not.toMatch(/\bsudo\b/);
      cleanup();
    }
  });

  it("work word for word for SSH keys of an account that is not root", () => {
    const said = show("ssh-keys").text().textContent ?? "";
    const [list, close, open] = ["ssh-keys-list", "ssh-passwords-close", "ssh-passwords-open"].map((id) => said.indexOf(command(id).text.split("\n")[0]));
    expect(list).toBeGreaterThan(0);
    // The list of keys is that of the account that types it, and closing and opening need root.
    expect(said.slice(0, list)).toContain("before any sudo -i");
    expect(said.slice(said.indexOf("From here on"), close)).toContain("need root. If you signed in with another name, type sudo -i first.");
    expect(said.slice(said.indexOf("If you locked yourself out"), open)).toContain("sudo -i");
  });

  it("name every log as the page Logs does, in the order of its list", () => {
    const page = show("logs");
    const terms = [...page.text().querySelectorAll("dt")].map((term) => term.textContent);
    expect(terms).toEqual([...logNames.values()]);
    expect(terms).toContain("Database server");
    expect(page.text()).toHaveTextContent("Choose the log, for example Database server.");
  });

  it("lead to the one before and the one after", () => {
    const page = show(docArticles[1]!.id);
    const more = within(screen.getByRole("navigation", { name: "More articles" }));
    fireEvent.click(more.getByRole("button", { name: `Previous ${docArticles[0]!.title}` }));
    expect(page.onSelectArticle).toHaveBeenLastCalledWith(docArticles[0]!.id);
    fireEvent.click(more.getByRole("button", { name: `Next ${docArticles[2]!.title}` }));
    expect(page.onSelectArticle).toHaveBeenLastCalledWith(docArticles[2]!.id);

    page.go(docArticles[0]!.id);
    expect(more.queryByRole("button", { name: /^Previous/ })).not.toBeInTheDocument();
    page.go(docArticles.at(-1)!.id);
    expect(more.queryByRole("button", { name: /^Next/ })).not.toBeInTheDocument();
  });

  it("list their headings, and a heading takes the focus", () => {
    const article = lookupDoc("postgres-connect")!;
    show(article.id);
    const list = within(screen.getByRole("navigation", { name: "In this article" }));
    expect(list.getAllByRole("button").map((button) => button.textContent)).toEqual(article.headings);
    fireEvent.click(list.getByRole("button", { name: "Examples" }));
    expect(screen.getByRole("heading", { level: 2, name: "Examples" })).toHaveFocus();
  });
});

describe("the contents", () => {
  it("list every article below its group, and open it", () => {
    const page = show(null);
    for (const group of docGroups) {
      expect(screen.getByRole("heading", { level: 2, name: group.title })).toBeInTheDocument();
      const entries = within(screen.getByRole("list", { name: group.title })).getAllByRole("button");
      const articles = docArticles.filter((article) => article.group === group.id);
      expect(entries).toHaveLength(articles.length);
      entries.forEach((entry, index) => {
        expect(entry).toHaveAccessibleName(articles[index]!.title);
        expect(entry).toHaveAccessibleDescription(articles[index]!.summary);
        fireEvent.click(entry);
        expect(page.onSelectArticle).toHaveBeenLastCalledWith(articles[index]!.id);
      });
    }
  });

  it("mark the article that is open, and get the focus back at its entry", () => {
    const page = show("logs");
    const entry = document.querySelector<HTMLElement>('[data-article="logs"]')!;
    expect(entry).toHaveAttribute("aria-current", "true");
    expect(document.querySelectorAll('.docs-index [aria-current="true"]')).toHaveLength(1);
    page.go(null);
    expect(document.querySelector('[data-article="logs"]')).toHaveFocus();
  });
});

describe("All commands", () => {
  it.each(systems)("shows every command once, below its group: %s", (system) => {
    const page = show("commands", null, undefined, system);
    const serverCommands = commandsFor(system);
    const shown = [...page.text().querySelectorAll('[id^="command-"]:not(#command-filter)')].map((element) => element.id);
    expect(shown.sort()).toEqual(serverCommands.map((item) => commandPlace(item.id)).sort());
    expect(within(page.text()).getAllByRole("heading", { level: 3 })).toHaveLength(serverCommands.length);
  });

  it("filters the list, and says when nothing fits", async () => {
    const page = show("commands");
    const filter = screen.getByRole("searchbox", { name: "Filter commands" });
    fireEvent.change(filter, { target: { value: "redis restart" } });
    await waitFor(() => expect(within(page.text()).queryByRole("heading", { name: "Restart PostgreSQL" })).toBeNull());
    expect(within(page.text()).getByRole("heading", { level: 3, name: "Restart Redis" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "In this article" })).not.toBeInTheDocument();
    fireEvent.change(filter, { target: { value: "zzz" } });
    await waitFor(() => expect(within(page.text()).queryAllByRole("heading", { level: 3 })).toHaveLength(0));
    expect(within(page.text()).getAllByRole("status")[0]).toHaveTextContent("No command matches");
  });

  it("opens at the command a search found, also when the filter hides it", async () => {
    const page = show("commands", commandPlace("redis-restart"));
    expect(document.getElementById(commandPlace("redis-restart"))).toHaveFocus();
    fireEvent.change(screen.getByRole("searchbox", { name: "Filter commands" }), { target: { value: "ufw" } });
    await waitFor(() => expect(document.getElementById(commandPlace("redis-restart"))).toBeNull());
    page.go("commands", commandPlace("redis-restart"), 2);
    await waitFor(() => expect(document.getElementById(commandPlace("redis-restart"))).toHaveFocus());
  });

  it("marks the command a search found until the next press", () => {
    show("commands", commandPlace("redis-restart"));
    const found = document.getElementById(commandPlace("redis-restart"));
    expect(found).toHaveAttribute("data-found");
    expect(document.querySelectorAll("[data-found]")).toHaveLength(1);
    fireEvent.pointerDown(document.body);
    expect(found).not.toHaveAttribute("data-found");
  });
});

describe("Restore by hand", () => {
  // Whoever has only the guide on GitHub must not get older commands than the console shows.
  it.each([
    "restore-name",
    "restore-move-aside",
    "restore-database",
    "restore-role",
    "restore-copies",
    "restore-put-back",
    "restore-look",
    "restore-delete-old",
  ])("%s is the same in the guide", async (id) => {
    const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
    const guide = files.readFileSync("../docs/BACKUP_RECOVERY.md", "utf8").replaceAll("\r", "");
    const text = lookupCommand(id, "debian")!.text.replace("$SET/FILE", "$$SET/postgres-0003.dump").replace("PROJECT_USER", "app_shop");
    expect(guide).toContain(text);
  });

  // ADR-033: the limit counts for postgres, too, and an index of a large table needs more. But a
  // project user may not lift it, and could not sign in from a shell in which all commands do.
  it("lift the limit for temporary files for each restore as postgres, and for nothing else", async () => {
    const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
    const guide = files.readFileSync("../docs/BACKUP_RECOVERY.md", "utf8");
    const restores = guide.split("\n").filter((line) => /pg_restore" --create .*--dbname=/.test(line));
    expect(restores).toHaveLength(2);
    for (const line of [...restores, command("restore-database").text]) {
      expect(line).toContain('PGOPTIONS="$PGOPTIONS -c temp_file_limit=-1" ');
    }
    for (const system of systems) {
      expect(lookupCommand("restore-choose", system)!.text).not.toContain("temp_file_limit");
    }
  });
});

describe("CommandLine", () => {
  it("copies exactly what is typed, with every line", async () => {
    const lines = command("logs-debug-on");
    expect(lines.text).toContain("\n");
    render(<CommandLine command={lines} />);
    fireEvent.click(screen.getByRole("button", { name: `Copy: ${lines.title}` }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Copied"));
    expect(writeText).toHaveBeenCalledExactlyOnceWith(lines.text);
  });

  it("shows the text whole, so that selecting it gives the same", () => {
    for (const item of serverCommands) {
      const { container } = render(<CommandLine command={item} />);
      expect(container.querySelector("code")?.textContent, item.id).toBe(item.text);
      cleanup();
    }
  });

  it("says so when the browser does not allow copying", async () => {
    writeText.mockRejectedValue(new Error("denied"));
    render(<CommandLine command={command("redis-restart")} />);
    fireEvent.click(screen.getByRole("button", { name: /^Copy/ }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("The browser did not allow copying."));
  });

  it("says before the command what it does to the server", () => {
    const { container, rerender } = render(<CommandLine command={command("redis-restart")} />);
    const effect = screen.getByText("Causes an interruption.");
    expect(effect.compareDocumentPosition(container.querySelector("code")!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    rerender(<CommandLine command={command("logs-debug-on")} />);
    expect(screen.getByText("Makes a change.")).toBeInTheDocument();
    rerender(<CommandLine command={command("redis-ping")} />);
    expect(container.querySelector(".command-effect")).toBeNull();
  });

  it("offers the terminal only when there is one, and does not run anything", () => {
    const onTry = vi.fn();
    const { rerender } = render(<CommandLine command={command("redis-restart")} />);
    expect(screen.queryByRole("button", { name: /terminal/ })).not.toBeInTheDocument();
    rerender(<CommandLine command={command("redis-restart")} onTry={onTry} />);
    fireEvent.click(screen.getByRole("button", { name: "Put into terminal: Restart Redis" }));
    expect(onTry).toHaveBeenCalledExactlyOnceWith(command("redis-restart").text);
  });

  it("offers only Copy for what has to be typed over SSH", () => {
    for (const id of ["terminal-on", "remove-app", "remove-everything", "remove-keep-remote"]) {
      render(<CommandLine command={command(id)} onTry={vi.fn()} />);
      expect(screen.getByRole("button", { name: /^Copy/ })).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /^Put into terminal/ })).toBeNull();
      cleanup();
    }
  });

  it("gets the terminal through the page, but program code does not", () => {
    const onTry = vi.fn();
    show("postgres-connect", null, onTry);
    expect(screen.getAllByRole("button", { name: /^Put into terminal/ }).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Copy: Node.js with pg" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Put into terminal: Node.js with pg" })).not.toBeInTheDocument();
  });
});

describe("the article on extensions", () => {
  it("is where the page Extensions sends the owner, and names the groups as that page does", () => {
    const page = show(extensionsArticle);
    expect(within(page.text()).getByRole("heading", { level: 1 })).toHaveTextContent("PostgreSQL extensions");
    const terms = [...page.text().querySelectorAll("dt")].map((term) => term.textContent);
    expect(terms.slice(0, 5)).toEqual(Object.values(groupNames));
  });

  it("has a case for each sentence of the page that links here", () => {
    const text = show("postgres-extensions").text();
    expect(
      within(text)
        .getAllByRole("heading", { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual([
      "The package sources of this server do not offer it",
      "It needs the updates of this server first",
      "The database has functions or types of its own in the schema public",
      "shared_preload_libraries was set by hand on this server",
      "This PostgreSQL was not set up by the Redgres installer",
      // The words with which the page names why a database keeps the version it had.
      "A view or a function uses a part that the update replaces",
      "PostgreSQL could run functions of the project with full rights",
      "No way leads from its version to the new one",
      "PostgreSQL has to restart first",
    ]);
  });

  it.each(systems)("%s: turns on a package source only where there is one to turn on", (system) => {
    const text = show("postgres-extensions", null, undefined, system).text();
    expect(within(text).queryByText("Turn on the package source CRB") !== null).toBe(system === "rhel");
    expect(lookupCommand("extension-crb", system) !== undefined).toBe(system === "rhel");
  });

  it.each(systems)("%s: the example that installs PostGIS by hand also works on AlmaLinux 9", (system) => {
    for (const id of ["restore-by-hand", "postgres-extensions"]) {
      const text = show(id, null, undefined, system).text().textContent;
      expect(text.includes("On AlmaLinux 9 PostGIS needs one library from the source CRB"), id).toBe(system === "rhel");
      expect(text.includes("dnf --enablerepo=crb install postgis37_19"), id).toBe(system === "rhel");
      cleanup();
    }
  });

  it.each(["restore", "restore-by-hand"])("%s: a restore that lacks one leads to the page that installs it", (id) => {
    expect(show(id).text()).toHaveTextContent(id === "restore" ? "Install them on that page, then restore again." : "look on its page Extensions first");
  });

  it("hands the names to psql as values, never as a part of the SQL", () => {
    for (const id of ["extension-by-hand", "extension-uses"]) {
      const { text } = command(id);
      expect(text, id).toContain(" -v name=NAME DATABASE <<");
      expect(text, id).toMatch(/:['"]name['"]/);
      expect(text.replace("-v name=NAME DATABASE", ""), id).not.toMatch(/NAME|DATABASE/);
    }
  });

  it("removes an extension only as PostgreSQL allows it, without CASCADE", () => {
    for (const system of systems) {
      expect(show("postgres-extensions", null, undefined, system).text().textContent).not.toMatch(/cascade/i);
      cleanup();
    }
  });
});
