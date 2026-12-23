import { useEffect, useRef, useState } from "react";
import { errorMessage, fetchStats, startCare } from "../../api/server";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SectionId } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import CareDialog, { type CareQuestion } from "./CareDialog";
import { isBusy, lookFailure, updatesSentence } from "./careText";
import CleanUp from "./CleanUp";
import RedgresRelease from "./RedgresRelease";
import Restarts from "./Restarts";
import RunPanel from "./RunPanel";
import SystemUpdates from "./SystemUpdates";
import { useCare } from "./useCare";
import { duration } from "./words";

type UpdatesPageProps = {
  csrf: string;
  /** A run has ended, and with it a service may have stopped or come back. */
  onServicesChanged?: () => void;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** What each section gets to ask for something. The button that was pressed gets the focus back. */
export type Ask = (question: CareQuestion, opener: HTMLElement) => void;

const repair = "curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash -s -- --repair";
const notLooked = "The server did not take the request. Try again.";

/** What waits on this server, what each action would do, and what happens now. */
export default function UpdatesPage({ csrf, onServicesChanged, onNavigate, onSelectArticle }: UpdatesPageProps) {
  const { care, error, silentSince, news, look, accept } = useCare((run) => {
    onServicesChanged?.();
    if (run.action === "upgrade" && !run.failed) {
      // This page still belongs to the version from before.
      window.location.reload();
    }
  });
  const [question, setQuestion] = useState<CareQuestion | null>(null);
  const [lookError, setLookError] = useState("");
  const [asking, setAsking] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const pageRef = useRef<HTMLElement>(null);
  const os = useSystemName();

  const state = care?.state ?? null;
  const run = care?.run ?? null;
  const busy = isBusy(run) || asking;
  const looking = asking || (busy && run?.action === "check");

  function ask(next: CareQuestion, from: HTMLElement) {
    opener.current = from;
    setQuestion(next);
  }

  async function lookAgain() {
    if (busy) {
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

  const lookButton = (
    <button
      type="button"
      className={care && !state ? "primary-button" : "text-button"}
      aria-disabled={busy || undefined}
      onClick={() => void lookAgain()}
    >
      <Icon name={looking ? "spinner" : "refresh"} size={16} className={looking ? "spinner" : undefined} />
      {state ? "Look again" : "Look now"}
    </button>
  );
  const lookFailed = care?.lookFailed ?? "";
  const unsupported = lookFailed === "not_supported";
  // The result of a look is the page itself, and why one failed is mostly told beside it.
  const shownRun = run && (run.action !== "check" || (run.failed && !lookFailed && news)) ? run : null;

  return (
    <article ref={pageRef} className="care-page" tabIndex={-1}>
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Updates and clean-up</h1>
            <p role="status">
              {looking
                ? "Looking for updates. This can take a minute."
                : state
                  ? unsupported
                    ? "Redgres can be upgraded here, and services restarted."
                    : `${updatesSentence(state)}${state.reboot_needed ? " The server needs a restart." : ""}`
                  : care?.available
                    ? lookFailed
                      ? "What this server needs is not known yet."
                      : "Nobody has looked for updates yet. Redgres does it once a day."
                    : care
                      ? "This page needs a small helper on the server."
                      : "Is everything up to date, and is there something to remove?"}{" "}
              {state && !looking && !unsupported ? <Looked at={state.at} /> : null}
            </p>
          </div>
          {care?.available ? lookButton : null}
        </div>
      </header>

      {error || lookError ? (
        <p className="form-warning" role="alert">
          {error || lookError}
        </p>
      ) : null}
      {lookFailed && !unsupported && !busy ? (
        <p className="form-warning" role="alert">
          {lookFailure(lookFailed)}
          {state ? ` What stands below is from ${formatMinute(state.at)} UTC.` : ""}
        </p>
      ) : null}

      {care === null ? (
        error ? null : (
          <CareSkeleton />
        )
      ) : !care.available ? (
        <NotHere onSelectArticle={onSelectArticle} />
      ) : (
        <>
          {shownRun && (news || isBusy(shownRun)) ? (
            <RunPanel
              key={shownRun.id}
              run={shownRun}
              silentSince={silentSince}
              news
              rebootNeeded={state?.reboot_needed ?? false}
              onNavigate={onNavigate}
              onCleanUp={() => document.getElementById("care-clean")?.scrollIntoView({ block: "start" })}
            />
          ) : null}
          {state ? <RedgresRelease release={state.release} busy={busy} onAsk={ask} /> : null}
          {state ? <SystemUpdates key={state.plan} state={state} os={os} busy={busy} onAsk={ask} /> : null}
          {state && !unsupported ? <CleanUp key={`clean ${state.plan}`} state={state} busy={busy} onAsk={ask} /> : null}
          <Restarts state={state} busy={busy} onAsk={ask} />
          {shownRun && !news && !isBusy(shownRun) ? (
            <RunPanel
              run={shownRun}
              silentSince={0}
              news={false}
              rebootNeeded={false}
              onNavigate={onNavigate}
              onCleanUp={() => {}}
            />
          ) : null}
        </>
      )}

      {question ? (
        <CareDialog
          csrf={csrf}
          question={question}
          returnFocusRef={opener}
          onStarted={(id, request) => {
            setQuestion(null);
            accept(id, request);
            // The buttons wait now, and what happens is told at the top.
            opener.current = pageRef.current;
            window.scrollTo({ top: 0 });
          }}
          onOutdated={look}
          onCancel={() => setQuestion(null)}
        />
      ) : null}
    </article>
  );
}

/** "Looked 3 hours ago", with the exact time in the tooltip. */
function Looked({ at }: { at: string }) {
  const ago = Date.now() - Date.parse(at);
  return (
    <span title={`${formatMinute(at)} UTC`}>
      Looked {ago < 60_000 ? "just now" : `${duration(ago)} ago`}.
    </span>
  );
}

/** What the system calls itself. The page works without it. */
function useSystemName(): string {
  const [name, setName] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    fetchStats(false, controller.signal)
      .then((stats) => {
        if (!controller.signal.aborted) {
          setName(displayText(stats?.system?.os ?? ""));
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, []);
  return name;
}

function NotHere({ onSelectArticle }: Pick<UpdatesPageProps, "onSelectArticle">) {
  return (
    <div className="care-missing">
      <p>
        The helper installs updates, cleans up and restarts services. Installing the same version of Redgres again adds it.
        Your data and settings stay.
      </p>
      <CopyCommand text={repair} label="Copy the command that adds the helper" />
      <p className="muted-copy">
        Everything on this page also works{" "}
        <button type="button" className="doc-link" onClick={() => onSelectArticle("updates", headingPlace("The same with commands"))}>
          with commands on the server
        </button>
        .
      </p>
    </div>
  );
}

function CareSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading what is waiting on this server.
      </p>
      {["Redgres", "System updates", "Clean-up", "Restart"].map((title) => (
        <section key={title} className="care-section" aria-hidden="true">
          <div className="care-head">
            <h2>{title}</h2>
          </div>
          <span className="loading-line" />
        </section>
      ))}
    </>
  );
}
