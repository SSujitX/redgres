import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { fetchCareOutput, type CareRun } from "../../api/server";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SectionId } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { Names, Said } from "../backups/BackupParts";
import { headingPlace } from "../docs/places";
import { articlePlace, extensionsArticle, type articleHeadings } from "../postgres/extensionText";
import {
  isBusy,
  refusedDatabases,
  runFailure,
  runFailureTitle,
  runNote,
  runResult,
  runShare,
  runStep,
  runTitle,
  startHelper,
  takesConsoleAway,
  type RunPlace,
} from "./careText";
import RunningPanel from "./RunningPanel";
import { duration } from "./words";

type RunPanelProps = {
  run: CareRun;
  silentSince: number;
  /** The result is new. Otherwise one quiet line is enough. */
  news: boolean;
  rebootNeeded: boolean;
  /** The page it stands on. */
  place?: RunPlace;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onCleanUp: (from: HTMLElement) => void;
  /** Where a service is restarted by itself. */
  onRestart?: () => void;
};

/** Where the article about extensions says what to do when the page does not do it. */
function byHand({ action, failed }: CareRun): { words: string; at: keyof typeof articleHeadings } {
  if (action === "extension-update" && failed !== "own_functions") {
    return { words: "What to do", at: failed === "no_update_path" ? "noWay" : "updateCases" };
  }
  return { words: "How to do it by hand", at: action === "extension-update" ? "update" : failed === "own_functions" ? "ownFunctions" : "preload" };
}

/** What the server does right now, or how the last action ended. */
export default function RunPanel({
  run,
  silentSince,
  news,
  rebootNeeded,
  place = "updates",
  onNavigate,
  onSelectArticle,
  onCleanUp,
  onRestart,
}: RunPanelProps) {
  if (isBusy(run)) {
    return <RunningRun run={run} silentSince={silentSince} />;
  }
  const at = run.ended_at ? `${formatMinute(run.ended_at)} UTC` : "";
  const took = run.ended_at && run.started_at ? Date.parse(run.ended_at) - Date.parse(run.started_at) : NaN;
  const began = run.failed !== "not_started";
  const when = [at, began && took >= 1000 ? `took ${duration(took)}` : ""].filter(Boolean).join(", ");
  if (!run.failed) {
    return (
      <section className={news ? "care-run care-run-done" : "care-section care-run-past"} aria-label="Last action">
        {news ? null : <h2>Last action</h2>}
        <p className="care-run-title" role={news ? "status" : undefined}>
          {news ? <Icon name="ok" size={18} /> : null}
          <span>
            <Said text={runResult(run, rebootNeeded, place)} />
          </span>
        </p>
        {news && runNote(run) ? <p className="care-run-step">{runNote(run)}</p> : null}
        <p className="care-run-step">{when}</p>
        <Output run={run} />
      </section>
    );
  }
  const { text, next } = runFailure(run, place);
  const refused = refusedDatabases(run);
  return (
    <section className={news ? "care-run care-run-failed" : "care-section care-run-past"} aria-label="Last action">
      {news ? null : <h2>Last action</h2>}
      <p className="care-run-title" role={news ? "alert" : undefined}>
        {news ? <Icon name="error" size={18} /> : null}
        <span>
          <Said text={runFailureTitle(run)} />
        </span>
      </p>
      <p className="care-run-step">
        <Said text={text} />
        {next === "logs" ? (
          <>
            {" "}
            <button type="button" className="link-button" onClick={() => onNavigate("logs")}>
              Open the logs
            </button>
          </>
        ) : null}
        {next === "clean" ? (
          <>
            {" "}
            <button type="button" className="link-button" onClick={(event) => onCleanUp(event.currentTarget)}>
              {place === "stats" ? "Free up space" : "Go to clean-up"}
            </button>
          </>
        ) : null}
        {next === "disk" ? (
          <>
            {" "}
            <button
              type="button"
              className="link-button"
              onClick={() => onSelectArticle("disk-space", headingPlace("If the disk is full"))}
            >
              What to do
            </button>
          </>
        ) : null}
        {next === "redis-data" ? (
          <>
            {" "}
            <button
              type="button"
              className="link-button"
              onClick={() => onSelectArticle("redis-restart", headingPlace("If Redis cannot read its data"))}
            >
              How to do both
            </button>
          </>
        ) : null}
        {next === "by-hand" ? (
          <>
            {" "}
            <button
              type="button"
              className="link-button"
              onClick={() => onSelectArticle(extensionsArticle, articlePlace(byHand(run).at))}
            >
              {byHand(run).words}
            </button>
          </>
        ) : null}
        {next === "restart" && onRestart ? (
          <>
            {" "}
            <button type="button" className="link-button" onClick={onRestart}>
              Go to Restart
            </button>
          </>
        ) : null}
      </p>
      {refused.length > 0 ? (
        <ul className="care-refused">
          {refused.map(({ databases, reason }) => (
            <li key={reason}>
              {/* The owner has to repair each of them, and only here stands which has this reason. */}
              <Names values={databases} all />: {reason}.
            </li>
          ))}
        </ul>
      ) : null}
      {next === "helper" ? <CopyCommand text={startHelper} label="Copy the command that starts the helper" /> : null}
      {news && runNote(run) ? <p className="care-run-step">{runNote(run)}</p> : null}
      <p className="care-run-step">{when}</p>
      {began ? <Output run={run} /> : null}
    </section>
  );
}

type RunningRunProps = {
  run: CareRun;
  silentSince: number;
  /** One line: what it is and how long it takes. For what is over in a moment. */
  short?: boolean;
};

/** An action of the server that is under way. */
export function RunningRun({ run, silentSince, short = false }: RunningRunProps) {
  return (
    <RunningPanel
      short={short}
      title={<Said text={runTitle(run)} />}
      step={runStep(run)}
      startedAt={run.started_at}
      share={runShare(run)}
      silentSince={silentSince}
      silentStep={takesConsoleAway(run) ? "The console is away, as expected. This page waits and comes back by itself." : undefined}
    >
      {short || run.waiting || silentSince > 0 ? null : <Output run={run} />}
    </RunningPanel>
  );
}

const outputEvery = 2_000;
const noOutput = "The output could not be read.";
const slack = 24;

/** What the programs printed, for whoever wants to see it. */
export function Output({ run }: { run: CareRun }) {
  const [open, setOpen] = useState(false);
  const [output, setOutput] = useState<{ text: string; cut: boolean } | null>(null);
  const [error, setError] = useState("");
  const box = useRef<HTMLPreElement>(null);
  const atEnd = useRef(true);
  const busy = isBusy(run);

  useEffect(() => {
    if (!open) {
      return;
    }
    const controller = new AbortController();
    let timer = 0;
    async function read(live: boolean) {
      const result = await fetchCareOutput(live, controller.signal).catch(() => null);
      if (controller.signal.aborted) {
        return;
      }
      if (result?.status === 200 && typeof result.body.text === "string") {
        setOutput({ text: result.body.text, cut: result.body.cut === true });
        setError("");
      } else {
        setError(noOutput);
      }
      if (busy) {
        timer = window.setTimeout(() => void read(true), outputEvery);
      }
    }
    void read(false);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [open, busy, run.id]);

  // The end stays in view, unless the reader has scrolled away from it.
  useLayoutEffect(() => {
    if (box.current && atEnd.current) {
      box.current.scrollTop = box.current.scrollHeight;
    }
  }, [output]);

  return (
    <div className="care-output">
      <button type="button" className="link-button" aria-expanded={open} onClick={() => setOpen((now) => !now)}>
        {open ? "Hide the output" : "Show the output"}
      </button>
      {open ? (
        output ? (
          <pre
            ref={box}
            tabIndex={0}
            aria-label="Output"
            onScroll={({ currentTarget: { scrollHeight, scrollTop, clientHeight } }) => {
              atEnd.current = scrollHeight - scrollTop - clientHeight <= slack;
            }}
          >
            {output.cut ? "… the start is left out …\n" : ""}
            {output.text || "Nothing was printed."}
          </pre>
        ) : (
          <p className="muted-copy">{error || "Loading the output."}</p>
        )
      ) : null}
      {open && output && error ? <p className="muted-copy">{error}</p> : null}
    </div>
  );
}
