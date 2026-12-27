import { Fragment, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import type { Extension, ExtensionDatabase, Extensions, ExtensionUse } from "../../api/extensions";
import type { CareRun } from "../../api/server";
import { IsolatedText } from "../../components/AuditText";
import Icon from "../../components/icons";
import NameText from "../../components/NameText";
import type { SectionId, UpdatesPart } from "../../nav";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { Said } from "../backups/BackupParts";
import type { CareQuestion } from "../server/CareDialog";
import { downWith, isBusy } from "../server/careText";
import { plainText } from "../server/words";
import ExtensionRun from "./ExtensionRun";
import {
  articlePlace,
  companionsIn,
  extensionsArticle,
  installIntro,
  installLine,
  isOlder,
  offSentence,
  outdatedSentence,
  outdatedUses,
  rowResult,
  rowState,
  turnOffIntro,
  turnOnIntro,
  unaskedSentence,
  updateAdvice,
  updateIntro,
  versionLine,
  type articleHeadings,
  type ListedExtension,
  type RowState,
} from "./extensionText";

/** A link to a place of the documentation, behind a sentence. */
type ToArticle = (words: string, at: keyof typeof articleHeadings) => ReactNode;

/** How a row stands when its files are here and PostgreSQL has said which version it offers. */
const hasVersion: ReadonlySet<string> = new Set<RowState["kind"] | "">(["on", "off", "none", "unasked"]);

/** With more databases than this the list can be folded at its end too. */
const longList = 10;

/** What a button is for, where its own word says only half: the question without its mark. */
const nameOf = (question: CareQuestion) => plainText(question.title).replace(/\?$/, "");

/** Asks for the installed version of an extension in databases that have an older one. */
type AskUpdate = (uses: readonly ExtensionUse[]) => CareQuestion;

/** What a row gets to ask for something. The button that was pressed gets the focus back. */
export type Ask = (question: CareQuestion, opener: HTMLElement) => void;

type ExtensionRowProps = {
  entry: ListedExtension;
  /** Undefined until the server has answered: the name and what it is for are known all the same. */
  extension?: Extension;
  answer: Extensions | null;
  /** Something runs on the server, or nobody knows whether something does. What would start more waits. */
  waits: boolean;
  /** What was started in this row since the page was opened, under way or ended. */
  run: CareRun | null;
  /** Since when the server has not answered while it runs, or 0. */
  silentSince: number;
  /** That run worked, and the server did not say since then how things stand. */
  outdated: boolean;
  onAsk: Ask;
  onNavigate: (id: SectionId) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** Names in a sentence, each where a name may wrap. Of many only the first, except where nothing else tells the rest. */
export function Names({ values, all = false }: { values: readonly string[]; all?: boolean }) {
  const shown = values.length > 4 && !all ? values.slice(0, 3) : values;
  const more = values.length - shown.length;
  return shown.map((value, index) => (
    <Fragment key={value}>
      {index === 0 ? "" : index === shown.length - 1 && more === 0 ? " and " : ", "}
      <IsolatedText value={value} identifier />
      {index === shown.length - 1 && more > 0 ? ` and ${more} more` : ""}
    </Fragment>
  ));
}

/** One extension: its name, what it is for, how it stands on this server, and at most one thing to do. */
export default function ExtensionRow({
  entry,
  extension,
  answer,
  waits,
  run,
  silentSince,
  outdated,
  onAsk,
  onNavigate,
  onOpenUpdates,
  onSelectArticle,
}: ExtensionRowProps) {
  const [open, setOpen] = useState(false);
  /** The run after which the databases opened by themselves. */
  const [openedFor, setOpenedFor] = useState("");
  const listId = useId();
  const opener = useRef<HTMLButtonElement>(null);
  /** The list was folded at its end. */
  const folded = useRef(false);
  // The end of a long list is far below its row, so the focus goes back to where it was opened, and the page with it.
  useLayoutEffect(() => {
    if (folded.current) {
      folded.current = false;
      opener.current?.focus({ preventScroll: true });
      opener.current?.scrollIntoView?.({ block: "nearest" });
    }
  }, [open]);
  const name = entry.display ?? entry.name;
  const state = extension && answer ? rowState(extension, answer) : null;
  /** Without the helper, or with a PostgreSQL that is not ours, the page only shows. */
  const changes = answer?.available === true;
  const toArticle: ToArticle = (words, at) => (
    <>
      {" "}
      <button type="button" className="doc-link" onClick={() => onSelectArticle(extensionsArticle, articlePlace(at))}>
        {words}
      </button>
    </>
  );
  /** A button that starts something on the server, and so waits while something else runs there. */
  const starts = (words: string, question: CareQuestion) => (
    <button
      type="button"
      className="text-button ext-act"
      aria-label={nameOf(question)}
      aria-disabled={waits || undefined}
      onClick={(event) => waits || onAsk(question, event.currentTarget)}
    >
      {words}
    </button>
  );

  /** The way back is told before the update, and what the application has to do after it. */
  const askUpdate: AskUpdate = (uses) => {
    const names = uses.map((use) => use.name);
    const to = displayText(extension?.version ?? "");
    const { before, after } = updateAdvice(entry.name, extension?.bundled === true);
    const others = answer ? companionsIn(entry.name, names, answer) : [];
    return {
      title: names.length === 1 ? [`Update ${name} in `, names, ` to ${to}?`] : `Update ${name} in ${countOf(names.length, "database")} to ${to}?`,
      intro: <Said text={updateIntro(uses, extension?.version ?? "")} />,
      confirm: "Update",
      request: { action: "extension-update", extension: entry.name, version: extension?.version ?? "", targets: names },
      children: (
        <>
          {before ? (
            <p>
              {before}{" "}
              <button type="button" className="doc-link" onClick={() => onNavigate("backups")}>
                Open backups
              </button>
            </p>
          ) : null}
          {after ? <p>{after}</p> : null}
          {others.length > 0 ? (
            <p>
              <Names values={others} /> {others.length === 1 ? "keeps its version, because it was" : "keep their versions, because they were"} added by hand.
              {toArticle("How to update by hand", "update")}
            </p>
          ) : null}
        </>
      ),
    };
  };

  let line: ReactNode = <span className="loading-line" />;
  let look = "";
  let act: ReactNode = null;
  let databases = false;
  switch (state?.kind) {
    case "on":
      look = "ext-on";
      line = (
        <>
          On in <Names values={state.databases} />.{state.unasked > 0 ? ` ${unaskedSentence(state.unasked)}` : ""}
        </>
      );
      databases = changes;
      break;
    case "off":
      line = offSentence(state.unasked, state.first);
      databases = changes;
      break;
    case "none":
      line = "There is no project database yet.";
      databases = changes;
      break;
    case "unasked":
      line = "No database could be asked.";
      databases = changes;
      break;
    case "install":
      line = installLine(state.package, answer?.major ?? 0);
      act = changes
        ? starts("Install", {
            title: `Install ${name}?`,
            intro: installIntro(state.package),
            confirm: "Install",
            request: { action: "extension-install", extension: entry.name, plan: state.package.plan },
          })
        : null;
      break;
    case "update":
      look = "care-needed";
      line = "It needs the updates of this server first.";
      act = changes ? (
        <button type="button" className="text-button ext-act" onClick={() => onNavigate("updates")}>
          Open updates
        </button>
      ) : null;
      break;
    case "sources":
      line = <>The package sources of this server do not offer it.{toArticle("What to do", "sources")}</>;
      break;
    case "absent":
      line = "Not installed.";
      break;
    case "load":
      look = "care-needed";
      line = changes ? "PostgreSQL has to load it when it starts. That takes one restart." : "PostgreSQL has to load it when it starts.";
      act = changes
        ? starts("Restart PostgreSQL", {
            title: `Restart PostgreSQL to load ${name}?`,
            intro: downWith.postgresql,
            agree: "Restart PostgreSQL and break the open connections",
            confirm: "Restart PostgreSQL",
            request: { action: "extension-load", extension: entry.name },
          })
        : null;
      break;
    case "elsewhere":
      look = "care-needed";
      line = (
        <>
          <code>shared_preload_libraries</code> was set by hand on this server. Add <code>{displayText(state.library)}</code> there.
          {toArticle("How to do that", "preload")}
        </>
      );
      break;
    case "silent":
      line = "PostgreSQL did not answer.";
      break;
  }
  if (extension && answer && hasVersion.has(state?.kind ?? "")) {
    const { text, waits: newer } = versionLine(extension, answer);
    line = text ? (
      <>
        {line}{" "}
        <span className="ext-version">
          {text}
          {newer ? (
            <>
              {" "}
              <button type="button" className="doc-link" onClick={() => onNavigate("updates")}>
                Open updates
              </button>
            </>
          ) : null}
        </span>
      </>
    ) : (
      line
    );
  }
  const late = extension && state?.kind === "on" ? outdatedUses(extension) : [];
  // The open list has the button for a single one beside its name.
  const tellsLate = late.length > 1 || (late.length === 1 && !(databases && open));
  // It can be turned on now, and choosing the databases is what comes next.
  if (run && databases && !isBusy(run) && !run.failed && openedFor !== run.id && (run.action === "extension-install" || run.action === "extension-load")) {
    setOpenedFor(run.id);
    setOpen(true);
  }
  if (databases) {
    act = (
      <button
        ref={opener}
        type="button"
        className="text-button ext-act"
        aria-label={`Databases of ${name}`}
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => setOpen((now) => !now)}
      >
        Databases
        <Icon name="chevron-down" size={14} />
      </button>
    );
  }

  return (
    <li className="ext-row" data-extension={entry.name}>
      <h3>
        {/* A long name breaks behind an underscore, never within a word. */}
        {entry.display ?? <NameText value={entry.name} />}
        {entry.display ? (
          <>
            <span className="visually-hidden">, in SQL</span> <code className="ext-sql">{entry.name}</code>
          </>
        ) : null}
      </h3>
      {act}
      <p className="ext-for">{entry.about}</p>
      <p className={`ext-state ${look}`.trim()}>{line}</p>
      {tellsLate ? (
        <div className="ext-late">
          <p>
            <Said text={outdatedSentence(late)} />
            {changes ? null : toArticle("How to update by hand", "update")}
          </p>
          {changes ? (
            <UpdateButton
              words={late.length === 1 ? `Update to ${displayText(extension?.version ?? "")}` : "Update in all databases"}
              of={late.length === 1 ? `${name} in ${displayText(late[0].name)}` : `${name} to ${displayText(extension?.version ?? "")}`}
              question={askUpdate(late)}
              waits={waits}
              onAsk={onAsk}
            />
          ) : null}
        </div>
      ) : null}
      {run || (databases && open) ? (
        <div className="ext-below">
          {run ? (
            <ExtensionRun
              key={run.id}
              run={run}
              silentSince={silentSince}
              result={rowResult(run, databases ? (answer?.databases.length ?? 0) : 0, !outdated ? "" : databases && open ? "list below" : "line above")}
              onNavigate={onNavigate}
              onSelectArticle={onSelectArticle}
              onOpenUpdates={onOpenUpdates}
            />
          ) : null}
          {databases && open && extension && answer ? (
            <>
              <DatabaseList
                id={listId}
                entry={entry}
                extension={extension}
                answer={answer}
                waits={waits}
                toArticle={toArticle}
                askUpdate={askUpdate}
                onAsk={onAsk}
                onNavigate={onNavigate}
              />
              {answer.databases.length > longList ? (
                <p className="care-more care-more-open ext-fold">
                  <button
                    type="button"
                    className="link-button"
                    aria-label={`Close this list, databases of ${name}`}
                    onClick={() => {
                      folded.current = true;
                      setOpen(false);
                    }}
                  >
                    Close this list
                  </button>
                </p>
              ) : null}
            </>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}

type UpdateButtonProps = {
  words: string;
  /** The rest of what it is for, which the eye has from the line it stands in. */
  of: string;
  question: CareQuestion;
  waits: boolean;
  onAsk: Ask;
};

function UpdateButton({ words, of, question, waits, onAsk }: UpdateButtonProps) {
  return (
    <button
      type="button"
      className="text-button"
      aria-label={`${words}: ${of}`}
      aria-disabled={waits || undefined}
      onClick={(event) => waits || onAsk(question, event.currentTarget)}
    >
      {words}
    </button>
  );
}

type DatabaseListProps = {
  id: string;
  entry: ListedExtension;
  extension: Extension;
  answer: Extensions;
  waits: boolean;
  toArticle: ToArticle;
  askUpdate: AskUpdate;
  onAsk: Ask;
  onNavigate: (id: SectionId) => void;
};

/** The project databases with one extension on or off in each. */
function DatabaseList({ id, entry, extension, answer, waits, toArticle, askUpdate, onAsk, onNavigate }: DatabaseListProps) {
  const name = entry.display ?? entry.name;
  if (answer.databases.length === 0) {
    return (
      <div id={id} className="ext-none">
        {/* That there is none stands in the line above. */}
        <p>Create one first. Then {name} can be turned on in it.</p>
        <button type="button" className="text-button" onClick={() => onNavigate("postgres-create")}>
          Create database
        </button>
      </div>
    );
  }
  return (
    <ul id={id} className="ext-databases" aria-label={`Databases of ${name}`}>
      {answer.databases.map((database) => (
        <DatabaseRow
          key={database.name}
          name={name}
          sql={entry.name}
          database={database}
          use={extension.databases.find((one) => one.name === database.name)}
          offered={extension.version}
          waits={waits}
          askUpdate={askUpdate}
          onAsk={onAsk}
        />
      ))}
      {answer.databasesCut ? (
        <li className="ext-cut">
          These are the first {countOf(answer.databases.length, "database")} by name. In the others it is turned on by hand.
          {toArticle("How to do that", "byHand")}
        </li>
      ) : null}
    </ul>
  );
}

type DatabaseRowProps = {
  /** The extension, as people call it and as SQL does. */
  name: string;
  sql: string;
  database: ExtensionDatabase;
  /** Undefined where it is off. */
  use?: ExtensionUse;
  /** The version that PostgreSQL would turn on now. */
  offered: string;
  waits: boolean;
  askUpdate: AskUpdate;
  onAsk: Ask;
};

function DatabaseRow({ name, sql, database, use, offered, waits, askUpdate, onAsk }: DatabaseRowProps) {
  const question: CareQuestion = use
    ? {
        title: [`Turn off ${name} in `, [database.name], "?"],
        intro: <Said text={turnOffIntro(sql, database.name)} />,
        confirm: "Turn off",
        request: { action: "extension-off", extension: sql, database: database.name },
      }
    : {
        title: [`Turn on ${name} in `, [database.name], "?"],
        intro: <Said text={turnOnIntro(sql, database.name)} />,
        confirm: "Turn on",
        request: { action: "extension-on", extension: sql, database: database.name },
      };
  return (
    <li data-database={database.name}>
      <IsolatedText value={database.name} identifier />
      {database.known ? (
        <>
          <span className="ext-off">
            {use ? <span className="ext-on">on{use.version ? `, version ${displayText(use.version)}` : ""}</span> : "off"}
            {/* After an older package was installed, or with a copy from a newer server. No button leads back. */}
            {use && offered && isOlder(offered, use.version) ? (
              <span className="ext-newer">The server has an older one, {displayText(offered)}.</span>
            ) : null}
          </span>
          <div className="ext-do">
            {/* Its package was updated since, and a database keeps the version it has. */}
            {use && isOlder(use.version, offered) ? (
              <UpdateButton words={`Update to ${displayText(offered)}`} of={`${name} in ${displayText(database.name)}`} question={askUpdate([use])} waits={waits} onAsk={onAsk} />
            ) : null}
            <button
              type="button"
              className="text-button"
              aria-label={nameOf(question)}
              aria-disabled={waits || undefined}
              onClick={(event) => waits || onAsk(question, event.currentTarget)}
            >
              {question.confirm}
            </button>
          </div>
        </>
      ) : (
        <span className="ext-off">could not be asked</span>
      )}
    </li>
  );
}
