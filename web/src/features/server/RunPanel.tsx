import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { fetchCareOutput, type CareRun } from "../../api/server";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SectionId } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { headingPlace } from "../docs/places";
import { isBusy, runFailure, runFailureTitle, runNote, runResult, runStep, runTitle, startHelper, takesConsoleAway, type RunPlace } from "./careText";
import { duration, stopwatch } from "./words";

/** After this the owner should not only wait. */
const longSilence = 300_000;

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
};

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
}: RunPanelProps) {
  if (isBusy(run)) {
    return <Running run={run} silentSince={silentSince} />;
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
          {runResult(run, rebootNeeded)}
        </p>
        {news && runNote(run) ? <p className="care-run-step">{runNote(run)}</p> : null}
        <p className="care-run-step">{when}</p>
        <Output run={run} />
      </section>
    );
  }
  const { text, next } = runFailure(run, place);
  return (
    <section className={news ? "care-run care-run-failed" : "care-section care-run-past"} aria-label="Last action">
      {news ? null : <h2>Last action</h2>}
      <p className="care-run-title" role={news ? "alert" : undefined}>
        {news ? <Icon name="error" size={18} /> : null}
        {runFailureTitle(run)}
      </p>
      <p className="care-run-step">
        {text}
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
      </p>
      {next === "helper" ? <CopyCommand text={startHelper} label="Copy the command that starts the helper" /> : null}
      {news && runNote(run) ? <p className="care-run-step">{runNote(run)}</p> : null}
      <p className="care-run-step">{when}</p>
      {began ? <Output run={run} /> : null}
    </section>
  );
}

function Running({ run, silentSince }: { run: CareRun; silentSince: number }) {
  const [now, setNow] = useState(Date.now);
  /** Known here from the start. After a reload it is what the server wrote down. */
  const [seenAt] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const began = run.started_at ? Date.parse(run.started_at) : seenAt;
  const away = silentSince > 0;
  const step = !away
    ? runStep(run)
    : now - silentSince > longSilence
      ? "The server has been silent for five minutes. If it stays away, look at it over SSH or in the panel of your hosting company."
      : takesConsoleAway(run)
        ? "The console is away, as expected. This page waits and comes back by itself."
        : "The server does not answer right now. This page keeps asking.";
  return (
    <section className="care-run care-run-on" aria-label="What the server does now">
      <p className="care-run-title">
        <Icon name="spinner" size={18} className="spinner" />
        {runTitle(run)}
        {/* Changes every second, so it is for the eyes only. */}
        <span className="care-run-time" aria-hidden="true">
          {stopwatch(now - began)}
        </span>
      </p>
      <p className="care-run-step" role="status">
        <span className="visually-hidden">{runTitle(run)}. </span>
        {step}
      </p>
      {run.waiting || away ? null : <Output run={run} />}
    </section>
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
