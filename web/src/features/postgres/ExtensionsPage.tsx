import { useEffect, useRef, useState } from "react";
import type { Extension, Extensions } from "../../api/extensions";
import { extensionGroups } from "../../api/extensions";
import { errorMessage, startCare, type CareRun } from "../../api/server";
import { IsolatedText } from "../../components/AuditText";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import type { SectionId, UpdatesPart } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { Names } from "../backups/BackupParts";
import CareDialog, { type CareQuestion } from "../server/CareDialog";
import { failedLook, isBusy, isExtensionAction, lookFailure } from "../server/careText";
import MissingHelper from "../server/MissingHelper";
import RunPanel, { Output } from "../server/RunPanel";
import { useCare } from "../server/useCare";
import { sinceThen } from "../server/words";
import ExtensionRow, { type Ask } from "./ExtensionRow";
import { articlePlace, countSentence, extensionsArticle, groupNames, listed } from "./extensionText";
import { useExtensions } from "./useExtensions";
import { usePressed } from "./usePressed";

type ExtensionsPageProps = {
  csrf: string;
  /** A run has ended, and PostgreSQL may have restarted with it. */
  onServicesChanged?: () => void;
  onNavigate: (section: SectionId) => void;
  /** Where the owner makes room or restarts PostgreSQL, when that has to come first. */
  onOpenUpdates: (part: UpdatesPart) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

const notLooked = "The server did not take the request, so it did not look.";
const postgresSilent = "PostgreSQL did not answer, so nobody knows in which databases the extensions are on.";
/** What the page is for, as long as it cannot say how things stand. */
const whatFor = "What can be added to PostgreSQL, and in which databases it is on.";

/** What PostgreSQL can be extended with on this server, and in which project databases each extension is on. */
export function ExtensionsPage({ csrf, onServicesChanged, onNavigate, onOpenUpdates, onSelectArticle }: ExtensionsPageProps) {
  const { answer, problem, read, retry } = useExtensions();
  /** The run that ended last, until the list that belongs to it is here. */
  const [unread, setUnread] = useState("");
  /** The list that was here when that run ended. As long as it is shown, it does not know of it. */
  const [before, setBefore] = useState<Extensions | null>(null);
  const { care, error, silentSince, news, look, accept } = useCare((ended) => {
    onServicesChanged?.();
    // What is installed, loaded or on can be different now.
    setUnread(ended.id);
    setBefore(answer);
    read(false, () => setUnread(""));
  });
  const [question, setQuestion] = useState<CareQuestion | null>(null);
  const [lookError, setLookError] = useState("");
  const [asking, setAsking] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  /** What was started here last. It is told in the row of its extension, and not at the top. */
  const [started, setStarted] = useState("");
  const keepFocus = usePressed();

  const run = care?.run ?? null;
  const settling = run !== null && run.id === unread;
  const busy = isBusy(run) || asking || settling;
  const looking = asking || (busy && run?.action === "check");
  const changes = answer?.available === true;

  // The server is back after a silence: what could not be read then can be read now.
  const silent = useRef(false);
  useEffect(() => {
    if (silent.current && error === "" && problem !== "") {
      read();
    }
    silent.current = error !== "";
  }, [error, problem, read]);

  const ask: Ask = (next, from) => {
    opener.current = from;
    setQuestion(next);
  };

  async function lookAgain() {
    if (busy || care === null) {
      return;
    }
    setAsking(true);
    setLookError("");
    try {
      const result = await startCare({ action: "check" }, "", csrf);
      if (result.status === 202 && typeof result.body.id === "string") {
        accept(result.body.id, { action: "check" });
      } else {
        setLookError(errorMessage(result.body, notLooked));
        look();
      }
    } catch {
      setLookError(notLooked);
    }
    setAsking(false);
  }

  /** The rows are there, also while nobody has said how they stand. */
  const rows = answer !== null || !problem;
  const own = rows && run?.id === started && listed.some(({ name }) => name === run.extension) ? run : null;
  // What worked is told together with what it changed. Until the new list is here, the page checks just that.
  const inRow: CareRun | null = own && settling && !own.failed ? { ...own, running: true, step: "checking" } : own;
  // A look is told in the sentence below the title, and what other pages started only while it keeps this one waiting.
  const shownRun = run && !own && run.action !== "check" && (isBusy(run) || isExtensionAction(run.action)) ? run : null;
  const lookFailed = care?.lookFailed ?? "";
  /** Nothing can be installed before the first look, so that comes first. */
  const neverLooked = answer?.available === true && answer.lookedAt === null;
  // PostgreSQL is away while it restarts, which the panel of the run says already.
  const postgresAway = answer !== null && !answer.postgres && !isBusy(run) && !settling;

  return (
    <article className="care-page ext-page" tabIndex={-1}>
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Extensions</h1>
            <p role="status">
              {looking ? (
                "Looking at what can be installed. This can take a minute."
              ) : answer === null || !answer.postgres ? (
                whatFor
              ) : answer.reason === "not_managed" ? (
                <>
                  This PostgreSQL was not set up by the Redgres installer, so extensions are added by hand.{" "}
                  <button type="button" className="doc-link" onClick={() => onSelectArticle(extensionsArticle, articlePlace("byHand"))}>
                    How to do that
                  </button>
                </>
              ) : (
                <>
                  {changes && answer.databases.length === 0 ? (
                    // What comes first on a new server. It holds for every extension, so no row says it again.
                    <>
                      <button type="button" className="doc-link" onClick={() => onNavigate("postgres-create")}>
                        Create a database
                      </button>{" "}
                      first.
                    </>
                  ) : (
                    countSentence(shown(answer), answer)
                  )}{" "}
                  {answer.reason === "job_missing" ? (
                    "To change that, this page needs a small helper on the server."
                  ) : !answer.available ? null : answer.lookedAt === null ? (
                    "Choose Look now to see what can be installed."
                  ) : (
                    <span title={`${formatMinute(answer.lookedAt)} UTC`}>Looked for packages {sinceThen(answer.lookedAt)}.</span>
                  )}
                </>
              )}
            </p>
          </div>
          {/* There from the start, so that the page does not move down for it. */}
          {(answer ? changes : !problem) ? (
            <button
              type="button"
              className={neverLooked ? "primary-button" : "text-button"}
              aria-disabled={busy || care === null || answer === null || undefined}
              onClick={() => void lookAgain()}
            >
              <Icon name={looking ? "spinner" : "refresh"} size={16} className={looking ? "spinner" : undefined} />
              {neverLooked ? "Look now" : "Look again"}
            </button>
          ) : null}
        </div>
      </header>

      {problem ? (
        <LoadProblem text={problem} onRetry={retry} />
      ) : postgresAway ? (
        <LoadProblem text={postgresSilent} onRetry={retry} />
      ) : error || lookError ? (
        <p className="form-warning" role="alert">
          {error || lookError}
        </p>
      ) : null}
      {changes && lookFailed && lookFailed !== "not_supported" && !busy && !problem ? (
        <div className="form-warning">
          <p role="alert">
            {lookFailure(lookFailed, run && failedLook(run, lookFailed) ? "The output names it." : "Look again, and the output names it.")}
            {answer?.lookedAt ? ` What an installation would bring is from ${formatMinute(answer.lookedAt)} UTC.` : ""}
          </p>
          {run && failedLook(run, lookFailed) ? <Output run={run} /> : null}
        </div>
      ) : null}

      {shownRun && (isBusy(shownRun) || news) ? (
        <RunPanel
          key={shownRun.id}
          run={shownRun}
          silentSince={silentSince}
          news
          rebootNeeded={false}
          place="extensions"
          onNavigate={onNavigate}
          onSelectArticle={onSelectArticle}
          onCleanUp={() => onOpenUpdates("clean")}
          onRestart={() => onOpenUpdates("restart")}
        />
      ) : null}

      {answer?.reason === "job_missing" ? (
        <div className="ext-lead">
          <MissingHelper need="extensions" onSelectArticle={onSelectArticle} />
        </div>
      ) : null}

      {!rows ? null : (
        <>
          {answer === null ? (
            <p className="visually-hidden" role="status">
              Loading where each extension is on.
            </p>
          ) : null}
          {extensionGroups.map((group) => (
            <section key={group} className="care-section" aria-labelledby={`ext-${group}`}>
              <div className="care-head">
                <h2 id={`ext-${group}`}>{groupNames[group]}</h2>
              </div>
              <ul className="service-list">
                {listed
                  .filter((entry) => entry.group === group)
                  .map((entry) => (
                    <ExtensionRow
                      key={entry.name}
                      entry={entry}
                      extension={answer?.extensions.find(({ name }) => name === entry.name)}
                      answer={answer}
                      waits={busy || care === null}
                      run={inRow?.extension === entry.name ? inRow : null}
                      silentSince={silentSince}
                      outdated={answer !== null && answer === before}
                      onAsk={ask}
                      onNavigate={onNavigate}
                      onOpenUpdates={onOpenUpdates}
                      onSelectArticle={onSelectArticle}
                    />
                  ))}
              </ul>
            </section>
          ))}
          {/* Where everything is added by hand, the line below the title leads there already. */}
          {answer && answer.reason !== "not_managed" ? (
            <p className="ext-more">
              Another extension?{" "}
              <button type="button" className="doc-link" onClick={() => onSelectArticle(extensionsArticle, articlePlace("byHand"))}>
                How to add it by hand
              </button>
            </p>
          ) : null}
        </>
      )}
      {answer ? <AddedByHand answer={answer} /> : null}

      {shownRun && !news && !isBusy(shownRun) ? (
        <RunPanel
          run={shownRun}
          silentSince={0}
          news={false}
          rebootNeeded={false}
          place="extensions"
          onNavigate={onNavigate}
          onSelectArticle={onSelectArticle}
          onCleanUp={() => onOpenUpdates("clean")}
          onRestart={() => onOpenUpdates("restart")}
        />
      ) : null}

      {question ? (
        <CareDialog
          csrf={csrf}
          question={question}
          returnFocusRef={opener}
          onStarted={(id, request) => {
            setQuestion(null);
            setStarted(id);
            accept(id, request);
            // The page stays where it is, because what happens now is told in the row of the button.
            keepFocus(opener.current);
            opener.current = null;
          }}
          onOutdated={() => {
            look();
            read(true);
          }}
          onCancel={() => setQuestion(null)}
        />
      ) : null}
    </article>
  );
}

/** The extensions that the page has words for. A server of another version may name more. */
function shown(answer: Extensions): Extension[] {
  return answer.extensions.filter(({ name }) => listed.some((entry) => entry.name === name));
}

/** What somebody turned on in a database that is not on the list. Redgres shows it and never changes it. */
function AddedByHand({ answer }: { answer: Extensions }) {
  const databases = answer.databases.filter((database) => database.others.length > 0);
  if (databases.length === 0) {
    return null;
  }
  return (
    <section className="care-section ext-others" aria-labelledby="ext-others">
      <div className="care-head">
        <h2 id="ext-others">Added by hand</h2>
      </div>
      {databases.map((database) => (
        <p key={database.name}>
          <IsolatedText value={database.name} identifier /> has <Names values={database.others} all />. Redgres leaves{" "}
          {database.others.length === 1 ? "it as it is" : "them as they are"}.
        </p>
      ))}
    </section>
  );
}
