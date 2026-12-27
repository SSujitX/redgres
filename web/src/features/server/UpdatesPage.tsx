import { useEffect, useRef, useState } from "react";
import { errorMessage, fetchStats, startCare, type CareRun } from "../../api/server";
import Icon from "../../components/icons";
import { showPart, useShownPart } from "../../components/useShownPart";
import type { SectionId, UpdatesPart } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import CareDialog, { type CareQuestion } from "./CareDialog";
import { failedLook, isBusy, lookFailure, updatesSentence } from "./careText";
import CleanUp from "./CleanUp";
import MissingHelper from "./MissingHelper";
import RedgresRelease from "./RedgresRelease";
import Restarts from "./Restarts";
import RunPanel, { Output } from "./RunPanel";
import SystemUpdates from "./SystemUpdates";
import { useCare } from "./useCare";
import { sinceThen } from "./words";

type UpdatesPageProps = {
  csrf: string;
  /** The part to show first, when another page led here. */
  part?: UpdatesPart | null;
  focusNonce?: number;
  /** A run has ended, and with it a service may have stopped or come back. */
  onServicesChanged?: () => void;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** What each section gets to ask for something. The button that was pressed gets the focus back. */
export type Ask = (question: CareQuestion, opener: HTMLElement) => void;

const notLooked = "The server did not take the request, so it did not look.";

/** What waits on this server, what each action would do, and what happens now. */
export default function UpdatesPage({ csrf, part = null, focusNonce = 0, onServicesChanged, onNavigate, onSelectArticle }: UpdatesPageProps) {
  /** The page looks by itself once at most, so that a look that fails does not go on for ever. */
  const looked = useRef(false);
  const { care, error, silentSince, news, look, accept } = useCare((run) => {
    onServicesChanged?.();
    if (run.action === "upgrade" && !run.failed) {
      // This page still belongs to the version from before.
      looked.current = true;
      window.location.reload();
    }
  });
  const [question, setQuestion] = useState<CareQuestion | null>(null);
  const [lookError, setLookError] = useState("");
  const [asking, setAsking] = useState(false);
  /** How the upgrade went, while the look after it is the last action. */
  const [before, setBefore] = useState<CareRun | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const pageRef = useRef<HTMLElement>(null);
  const os = useSystemName();
  useShownPart(pageRef, part && partId(part), focusNonce, care === null ? 0 : 1);
  const showCleanUp = () => showPart(document.getElementById(partId("clean")));
  const showRestart = () => showPart(document.getElementById(partId("restart")));

  const state = care?.state ?? null;
  const run = care?.run ?? null;
  const busy = isBusy(run) || asking;
  const looking = asking || (busy && run?.action === "check");

  function ask(next: CareQuestion, from: HTMLElement) {
    opener.current = from;
    setQuestion(next);
  }

  // The version from before did not know the patch of Redis that came with this one.
  useEffect(() => {
    if (state?.outdated && !busy && !looked.current) {
      looked.current = true;
      void lookAgain(true);
    }
  });

  async function lookAgain(byItself = false) {
    if (busy || care === null) {
      return;
    }
    setAsking(true);
    setLookError("");
    setBefore(byItself && news && run?.action === "upgrade" ? run : null);
    try {
      const result = await startCare({ action: "check" }, "", csrf);
      if (result.status === 202 && typeof result.body.id === "string") {
        accept(result.body.id, { action: "check" });
      } else {
        setLookError(byItself ? "" : errorMessage(result.body, notLooked));
        look();
      }
    } catch {
      setLookError(byItself ? "" : notLooked);
    }
    setAsking(false);
  }

  const lookButton = (
    <button
      type="button"
      className={care && !state ? "primary-button" : "text-button"}
      aria-disabled={busy || care === null || undefined}
      onClick={() => void lookAgain()}
    >
      <Icon name={looking ? "spinner" : "refresh"} size={16} className={looking ? "spinner" : undefined} />
      {care && !state ? "Look now" : "Look again"}
    </button>
  );
  const lookFailed = care?.lookFailed ?? "";
  const unsupported = lookFailed === "not_supported";
  // The result of a look is the page itself, and why one failed is mostly told beside it.
  const last = before && run?.action === "check" ? before : run;
  const fresh = news || last !== run;
  const shownRun = last && (last.action !== "check" || (last.failed && !lookFailed && news)) ? last : null;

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
          {/* There from the start, so that the page does not move down for it. */}
          {(care ? care.available : !error) ? lookButton : null}
        </div>
      </header>

      {error || lookError ? (
        <p className="form-warning" role="alert">
          {error || lookError}
        </p>
      ) : null}
      {lookFailed && !unsupported && !busy ? (
        <div className="form-warning">
          <p role="alert">
            {lookFailure(lookFailed, run && failedLook(run, lookFailed) ? "The output names it." : "Look again, and the output names it.")}
            {state ? ` What stands below is from ${formatMinute(state.at)} UTC.` : ""}
          </p>
          {run && failedLook(run, lookFailed) ? <Output run={run} /> : null}
        </div>
      ) : null}

      {care === null ? (
        error ? null : (
          <CareSkeleton />
        )
      ) : !care.available ? (
        <MissingHelper onSelectArticle={onSelectArticle} />
      ) : (
        <>
          {shownRun && (fresh || isBusy(shownRun)) ? (
            <RunPanel
              key={shownRun.id}
              run={shownRun}
              silentSince={silentSince}
              news
              rebootNeeded={state?.reboot_needed ?? false}
              onNavigate={onNavigate}
              onSelectArticle={onSelectArticle}
              onCleanUp={showCleanUp}
              onRestart={showRestart}
            />
          ) : null}
          {state ? (
            <RedgresRelease
              // After an upgrade by hand or on this page it is another one.
              key={state.release.installed}
              release={state.release}
              busy={busy}
              upgraded={fresh && last?.action === "upgrade" && !isBusy(last) && !last.failed && last.version === state.release.installed}
              onAsk={ask}
              onNavigate={onNavigate}
              onSelectArticle={onSelectArticle}
            />
          ) : null}
          {state ? <SystemUpdates key={state.plan} state={state} os={os} busy={busy} onAsk={ask} onSelectArticle={onSelectArticle} /> : null}
          {state && !unsupported ? <CleanUp key={`clean ${state.plan}`} state={state} busy={busy} onAsk={ask} /> : null}
          <Restarts state={state} busy={busy} onAsk={ask} />
          {shownRun && !fresh && !isBusy(shownRun) ? (
            <RunPanel
              run={shownRun}
              silentSince={0}
              news={false}
              rebootNeeded={false}
              onNavigate={onNavigate}
              onSelectArticle={onSelectArticle}
              onCleanUp={showCleanUp}
              onRestart={showRestart}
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
            setBefore(null);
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

/** The id of the heading of a part. */
function partId(part: UpdatesPart): string {
  return `care-${part}`;
}

/** "Looked 3 hours ago", with the exact time in the tooltip. */
function Looked({ at }: { at: string }) {
  return <span title={`${formatMinute(at)} UTC`}>Looked {sinceThen(at)}.</span>;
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

function CareSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading what is waiting on this server.
      </p>
      {/* The notes of a newer version can be long. What stands below them comes with them, so that nothing moves. */}
      <section className="care-section" aria-hidden="true">
        <div className="care-head">
          <h2>Redgres</h2>
        </div>
        <p className="care-state">
          <span className="loading-line" />
        </p>
      </section>
    </>
  );
}
