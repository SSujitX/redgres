import { Fragment, useId, useState, type ReactNode } from "react";
import type { Extension, ExtensionDatabase, Extensions } from "../../api/extensions";
import { IsolatedText } from "../../components/AuditText";
import Icon from "../../components/icons";
import NameText from "../../components/NameText";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import type { CareQuestion } from "../server/CareDialog";
import { downWith } from "../server/careText";
import { extensionsArticle, installIntro, installLine, rowState, unaskedSentence, type ListedExtension } from "./extensionText";

/** What a row gets to ask for something. The button that was pressed gets the focus back. */
export type Ask = (question: CareQuestion, opener: HTMLElement) => void;

type ExtensionRowProps = {
  entry: ListedExtension;
  /** Undefined until the server has answered: the name and what it is for are known all the same. */
  extension?: Extension;
  answer: Extensions | null;
  /** Something runs on the server, or nobody knows whether something does. What would start more waits. */
  waits: boolean;
  onAsk: Ask;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** The first of many names, each where a name may wrap. */
export function Names({ values }: { values: readonly string[] }) {
  const shown = values.length > 4 ? values.slice(0, 3) : values;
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
export default function ExtensionRow({ entry, extension, answer, waits, onAsk, onNavigate, onSelectArticle }: ExtensionRowProps) {
  const [open, setOpen] = useState(false);
  const listId = useId();
  const name = entry.display ?? entry.name;
  const state = extension && answer ? rowState(extension, answer) : null;
  /** Without the helper, or with a PostgreSQL that is not ours, the page only shows. */
  const changes = answer?.available === true;
  const toArticle = (words: string) => (
    <>
      {" "}
      <button type="button" className="doc-link" onClick={() => onSelectArticle(extensionsArticle)}>
        {words}
      </button>
    </>
  );
  /** A button that starts something on the server, and so waits while something else runs there. */
  const starts = (words: string, question: CareQuestion) => (
    <button
      type="button"
      className="text-button ext-act"
      aria-label={question.title.replace(/\?$/, "")}
      aria-disabled={waits || undefined}
      onClick={(event) => waits || onAsk(question, event.currentTarget)}
    >
      {words}
    </button>
  );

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
      line = state.unasked > 0 ? `Not on in a database that answered. ${unaskedSentence(state.unasked)}` : "Not on in a database.";
      databases = changes;
      break;
    case "install":
      line = installLine(state.package);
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
      line = "Its package needs the newest PostgreSQL first.";
      act = changes ? (
        <button type="button" className="text-button ext-act" onClick={() => onNavigate("updates")}>
          Open updates
        </button>
      ) : null;
      break;
    case "sources":
      line = <>The package sources of this server do not offer it.{toArticle("What to do")}</>;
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
          {toArticle("How to do that")}
        </>
      );
      break;
    case "silent":
      line = "PostgreSQL did not answer.";
      break;
  }
  if (databases) {
    act = (
      <button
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
    <li className="ext-row">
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
      {databases && open && extension && answer ? (
        <DatabaseList
          id={listId}
          entry={entry}
          extension={extension}
          answer={answer}
          waits={waits}
          onAsk={onAsk}
          onNavigate={onNavigate}
        />
      ) : null}
    </li>
  );
}

type DatabaseListProps = {
  id: string;
  entry: ListedExtension;
  extension: Extension;
  answer: Extensions;
  waits: boolean;
  onAsk: Ask;
  onNavigate: (id: SectionId) => void;
};

/** The project databases with one extension on or off in each. */
function DatabaseList({ id, entry, extension, answer, waits, onAsk, onNavigate }: DatabaseListProps) {
  const name = entry.display ?? entry.name;
  if (answer.databases.length === 0) {
    return (
      <div id={id} className="ext-none">
        <p>There is no project database yet.</p>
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
          on={extension.databases.includes(database.name)}
          version={extension.version}
          waits={waits}
          onAsk={onAsk}
        />
      ))}
      {answer.databasesCut ? <li className="ext-cut">There are more databases than this list holds.</li> : null}
    </ul>
  );
}

type DatabaseRowProps = {
  /** The extension, as people call it and as SQL does. */
  name: string;
  sql: string;
  database: ExtensionDatabase;
  on: boolean;
  version: string;
  waits: boolean;
  onAsk: Ask;
};

function DatabaseRow({ name, sql, database, on, version, waits, onAsk }: DatabaseRowProps) {
  const shown = displayText(database.name);
  const question: CareQuestion = on
    ? {
        title: `Turn off ${name} in ${shown}?`,
        intro: `Takes its types and functions out of the database ${shown}. While a column, an index or a view still uses it, PostgreSQL refuses and nothing changes.`,
        confirm: "Turn off",
        request: { action: "extension-off", extension: sql, database: database.name },
      }
    : {
        title: `Turn on ${name} in ${shown}?`,
        intro: `Adds its types and functions to the database ${shown}. Nothing that is there changes.`,
        confirm: "Turn on",
        request: { action: "extension-on", extension: sql, database: database.name },
      };
  return (
    <li>
      <IsolatedText value={database.name} identifier />
      {database.known ? (
        <>
          <span className={on ? "ext-on" : "ext-off"}>{on ? `on${version ? `, version ${displayText(version)}` : ""}` : "off"}</span>
          <button
            type="button"
            className="text-button"
            aria-label={question.title.replace(/\?$/, "")}
            aria-disabled={waits || undefined}
            onClick={(event) => waits || onAsk(question, event.currentTarget)}
          >
            {question.confirm}
          </button>
        </>
      ) : (
        <span className="ext-off">could not be asked</span>
      )}
    </li>
  );
}
