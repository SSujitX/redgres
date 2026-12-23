import { memo, useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent } from "react";
import { errorMessage, fetchLogSources, type LogEntry, type LogQuery, type LogSource } from "../../api/logs";
import CopyButton from "../../components/CopyButton";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SettingsPart } from "../../nav";
import { copyText } from "../../text/copyText";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { LogReader, type LogView as LogViewState } from "./LogReader";
import { asFile, belongsTo, isFiltered, logText, nothingFound, originBeside, spans, splitMatches, folderAndFile } from "./lines";
import { arrangeSources, type NamedSource, type SourceGroup } from "./sources";

const unavailable = "The logs of this server are unavailable.";
const startHelper = "sudo systemctl enable --now redgres-logs.socket";
const typingPause = 300;
/** This close to the end counts as being there. */
const endSlack = 24;
const loadOlderWithin = 600;

/** The log that was read last, until the page is loaded again. */
let lastSource = "";

/** Every log of this server, one at a time. */
export default function LogsPage({ onOpenSettings = () => {} }: { onOpenSettings?: (part: SettingsPart) => void }) {
  const [sources, setSources] = useState<LogSource[] | null>(null);
  const [error, setError] = useState("");
  const [chosen, setChosen] = useState(lastSource);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    fetchLogSources(controller.signal)
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200 && Array.isArray(result.body.sources)) {
          setSources(result.body.sources);
        } else {
          setError(errorMessage(result.body, unavailable));
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setError(unavailable);
        }
      });
    return () => controller.abort();
  }, [attempt]);

  const { groups, missing } = arrangeSources(sources ?? []);
  const all = groups.flatMap((group) => group.sources);
  const source = all.find((item) => item.id === chosen) ?? all[0];

  function choose(id: string) {
    lastSource = id;
    setChosen(id);
  }

  return (
    <article className="logs-page">
      <header className="page-header">
        <h1>Logs</h1>
        <p>What each part of this server writes down as it works. The newest line is last.</p>
      </header>
      {error ? (
        <LogsUnavailable error={error} onRetry={() => setAttempt((n) => n + 1)} />
      ) : sources === null ? (
        <LogsSkeleton />
      ) : source === undefined ? (
        <p className="muted-copy">This server has no log that Redgres can read.</p>
      ) : (
        <div className="logs-layout">
          <SourceList groups={groups} missing={missing} current={source.id} onChoose={choose} />
          <LogView key={source.id} source={source} groups={groups} missing={missing} onChoose={choose} />
          <p className="logs-note">
            Passwords and tokens that Redgres recognises are hidden. A log can still hold data of your projects. The oldest
            lines are deleted when the logs take too much space.{" "}
            <button type="button" className="doc-link" onClick={() => onOpenSettings("records")}>
              Change the limit
            </button>
          </p>
        </div>
      )}
    </article>
  );
}

function LogsUnavailable({ error, onRetry }: { error: string; onRetry: () => void }) {
  return (
    <div className="logs-unavailable">
      <p className="form-warning" role="alert">
        {error}
      </p>
      <p>A small service on the server reads the logs. If it is not running, this starts it:</p>
      <CopyCommand text={startHelper} label="Copy the command that starts the service" />
      <button type="button" className="text-button" onClick={onRetry}>
        <Icon name="refresh" size={16} />
        Try again
      </button>
    </div>
  );
}

function LogsSkeleton() {
  return (
    <div className="logs-layout" aria-busy="true">
      <p className="visually-hidden" role="status">
        Loading the list of logs.
      </p>
      <div className="log-sources" />
      <div className="log-frame" />
    </div>
  );
}

type SourceListProps = {
  groups: SourceGroup[];
  missing: NamedSource[];
  current: string;
  onChoose: (id: string) => void;
};

function SourceList({ groups, missing, current, onChoose }: SourceListProps) {
  return (
    <nav className="log-sources" aria-label="Logs">
      {groups.map((group) => (
        <section key={group.title}>
          <h2>{group.title}</h2>
          <ul>
            {group.sources.map((source) => (
              <li key={source.id}>
                <button
                  type="button"
                  className="log-source"
                  title={source.about}
                  aria-current={source.id === current || undefined}
                  onClick={() => onChoose(source.id)}
                >
                  {source.name}
                </button>
              </li>
            ))}
          </ul>
        </section>
      ))}
      {missing.length > 0 ? (
        <section>
          <h2>Not on this server</h2>
          <ul>
            {missing.map((source) => (
              <li key={source.id} className="log-source-missing" title={source.about}>
                {source.name}
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </nav>
  );
}

type LogViewProps = Omit<SourceListProps, "current"> & { source: NamedSource };

const levels = [
  { value: "", label: "All" },
  { value: "warning", label: "Warnings" },
  { value: "error", label: "Errors" },
] as const;

function LogView({ source, groups, missing, onChoose }: LogViewProps) {
  const [reader] = useState(() => new LogReader());
  const view = useSyncExternalStore(reader.subscribe, reader.snapshot);
  const [level, setLevel] = useState<LogQuery["level"]>("");
  const [since, setSince] = useState<LogQuery["since"]>("");
  const [typed, setTyped] = useState("");
  const [text, setText] = useState("");
  const [copied, setCopied] = useState(false);
  const { shown } = view;
  const origin = view.entries[0]?.origin ?? "";
  const oneOrigin = view.entries.every((entry) => entry.origin === origin);
  // Once lines of several origins were here the column stays, and the text does not jump again.
  const [originColumn, setOriginColumn] = useState(source.id === "postgres");
  if (!originColumn && !oneOrigin) {
    setOriginColumn(true);
  }
  const beside = displayText(originBeside(source.origin, originColumn ? "" : origin));

  useEffect(() => {
    void reader.open({ source: source.id, level, since, text });
  }, [reader, source.id, level, since, text]);

  useEffect(() => {
    document.addEventListener("visibilitychange", reader.onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", reader.onVisibility);
      reader.stop();
    };
  }, [reader]);

  useEffect(() => {
    const timer = window.setTimeout(() => setText(typed.trim()), typed === "" ? 0 : typingPause);
    return () => window.clearTimeout(timer);
  }, [typed]);

  useEffect(() => {
    if (!copied) {
      return;
    }
    const timer = window.setTimeout(() => setCopied(false), 2500);
    return () => window.clearTimeout(timer);
  }, [copied]);

  function save() {
    const address = URL.createObjectURL(new Blob([asFile(view.entries)], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = address;
    link.download = `${source.id}-${new Date().toISOString().slice(0, 19).replaceAll(":", "-")}.log`;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(address), 1000);
  }

  function clear() {
    setLevel("");
    setSince("");
    setTyped("");
    setText("");
  }

  const live = view.live !== "off";
  const liveWord = { on: "Live", off: "Paused", retrying: "Trying again" }[view.live];
  const liveAction = live ? "Stop showing new lines" : "Show new lines as they come";
  return (
    <section className="log-frame" aria-labelledby="log-name">
      <div className="log-controls">
        <div className="log-head">
          <div className="log-title">
            <h2 id="log-name">{source.name}</h2>
            {beside ? (
              <p className="log-origin identifier" title={beside}>
                {folderAndFile(beside).map((part, index) => (
                  <span key={index}>{part}</span>
                ))}
              </p>
            ) : null}
          </div>
          <label className="log-choice">
            <span className="visually-hidden">Log</span>
            <select value={source.id} onChange={(event) => onChoose(event.target.value)}>
              {groups.map((group) => (
                <optgroup key={group.title} label={group.title}>
                  {group.sources.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name}
                    </option>
                  ))}
                </optgroup>
              ))}
              {missing.length > 0 ? (
                <optgroup label="Not on this server" disabled>
                  {missing.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name}
                    </option>
                  ))}
                </optgroup>
              ) : null}
            </select>
          </label>
          <div className="log-actions">
            <CopyButton
              label="Copy the lines on this page"
              copied={copied}
              disabled={view.entries.length === 0}
              onClick={() => void copyText(asFile(view.entries)).then(setCopied)}
            />
            <button
              type="button"
              className="text-button"
              aria-label="Save the lines on this page to a file"
              disabled={view.entries.length === 0}
              onClick={save}
            >
              <Icon name="save" size={16} />
              Save
            </button>
            <button
              type="button"
              className={`text-button log-live log-live-${view.live}`}
              aria-label={`${liveWord}. ${liveAction}`}
              title={liveAction}
              onClick={() => reader.follow(!live)}
            >
              {liveWord}
            </button>
          </div>
        </div>

        <div className="log-filters">
          <fieldset className="segmented log-levels">
            <legend className="visually-hidden">Show</legend>
            {levels.map((item) => (
              <label key={item.label}>
                <input
                  type="radio"
                  name="log-level"
                  checked={level === item.value}
                  onChange={() => setLevel(item.value)}
                />
                {item.label}
              </label>
            ))}
          </fieldset>
          <label>
            <span className="visually-hidden">Time</span>
            <select value={since} onChange={(event) => setSince(event.target.value as LogQuery["since"])}>
              <option value="">Any time</option>
              {Object.entries(spans).map(([value, label]) => (
                <option key={value} value={value}>
                  {label === "hour" ? "1 hour" : label}
                </option>
              ))}
            </select>
          </label>
          <div className="log-search">
            <Icon name="search" size={16} />
            <input
              type="search"
              aria-label="Find in this log"
              placeholder="Find in this log"
              autoComplete="off"
              spellCheck={false}
              maxLength={200}
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
            />
            {typed ? (
              <button type="button" className="icon-button" aria-label="Clear the text" title="Clear" onClick={() => setTyped("")}>
                <Icon name="close" size={16} />
              </button>
            ) : null}
          </div>
        </div>
      </div>

      {view.phase === "failed" ? (
        <div className="log-empty">
          <p className="form-warning" role="alert">
            {view.error}
          </p>
          <button
            type="button"
            className="text-button"
            onClick={() => void reader.open({ source: source.id, level, since, text })}
          >
            <Icon name="refresh" size={16} />
            Try again
          </button>
        </div>
      ) : shown === null ? (
        <LinesSkeleton />
      ) : view.entries.length > 0 ? (
        <Lines key={JSON.stringify(shown)} reader={reader} shown={shown} originColumn={originColumn} originBesideName={beside !== displayText(source.origin)} />
      ) : (
        <div className="log-empty">
          <p role="status">{isFiltered(shown) ? nothingFound(shown) : "This log is empty."}</p>
          <div className="log-empty-actions">
            {view.older === "none" ? null : (
              <button
                type="button"
                className="text-button"
                aria-disabled={view.older === "loading" || undefined}
                onClick={() => void reader.loadOlder()}
              >
                Look further back
              </button>
            )}
            {isFiltered(shown) ? (
              <button type="button" className="text-button" onClick={clear}>
                Show everything
              </button>
            ) : null}
          </div>
        </div>
      )}
      <p className="visually-hidden" role="status">
        {copied ? "Copied" : view.phase === "loading" && shown === null ? "Loading the log." : ""}
      </p>
    </section>
  );
}

const dayFormat = new Intl.DateTimeFormat(undefined, { weekday: "long", day: "numeric", month: "long", year: "numeric" });
const timeFormat = new Intl.DateTimeFormat(undefined, {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});

type LinesProps = { reader: LogReader; shown: LogQuery; originColumn: boolean; originBesideName: boolean };

/**
 * Marks the lines that are cut, because only they have more to show. All sizes are read before
 * anything is written, so the browser lays the page out once.
 */
function markCut(box: HTMLElement) {
  const texts = [...box.querySelectorAll<HTMLElement>(".log-line:not(.log-line-open) > .log-text")];
  const cut = texts.map((text) => text.scrollWidth > text.clientWidth || text.scrollHeight > text.clientHeight + 2);
  texts.forEach((text, index) => text.parentElement?.toggleAttribute("data-cut", cut[index]));
}

function Lines({ reader, shown, originColumn, originBesideName }: LinesProps) {
  const view = useSyncExternalStore(reader.subscribe, reader.snapshot);
  const [openLines, setOpenLines] = useState<ReadonlySet<string>>(new Set());
  const [current, setCurrent] = useState<string | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const before = useRef({ first: "", height: 0 });
  const { entries, older } = view;
  const first = entries[0].id;
  const last = entries[entries.length - 1].id;

  /** Whoever marks text to copy it is reading as well, and the lines must not move. */
  const look = useCallback(() => {
    const element = box.current;
    if (!element) {
      return;
    }
    const selection = window.getSelection();
    const selecting = selection?.isCollapsed === false && element.contains(selection.anchorNode);
    before.current.height = element.scrollHeight;
    reader.look(!selecting && element.scrollHeight - element.scrollTop - element.clientHeight <= endSlack);
    if (element.scrollTop < loadOlderWithin && reader.snapshot().older === "more") {
      void reader.loadOlder();
    }
  }, [reader]);

  // New lines go to the end, older ones push everything down. The text under the eyes stays.
  useLayoutEffect(() => {
    const element = box.current;
    if (!element) {
      return;
    }
    if (reader.snapshot().atEnd) {
      element.scrollTop = element.scrollHeight;
    } else if (before.current.first !== first) {
      element.scrollTop += element.scrollHeight - before.current.height;
    }
    before.current = { first, height: element.scrollHeight };
  }, [reader, first, last]);

  useLayoutEffect(() => {
    if (box.current) {
      markCut(box.current);
    }
  }, [first, last, openLines, originColumn]);

  useEffect(look, [look, openLines, first, older]);

  useEffect(() => {
    const element = box.current;
    if (!element) {
      return;
    }
    // The frame changes its size with the window, and the end has to stay the end.
    const watch = new ResizeObserver(() => {
      if (reader.snapshot().atEnd) {
        element.scrollTop = element.scrollHeight;
      }
      markCut(element);
      look();
    });
    watch.observe(element);
    document.addEventListener("selectionchange", look);
    return () => {
      watch.disconnect();
      document.removeEventListener("selectionchange", look);
    };
  }, [reader, look]);

  function toEnd() {
    const element = box.current;
    if (element) {
      window.getSelection()?.removeAllRanges();
      element.scrollTop = element.scrollHeight;
      look();
    }
  }

  const toggle = useCallback((id: string) => {
    setCurrent(id);
    setOpenLines((lines) => {
      const next = new Set(lines);
      if (!next.delete(id)) {
        next.add(id);
      }
      return next;
    });
  }, []);

  function onKeyDown(event: KeyboardEvent) {
    const buttons = [...(box.current?.querySelectorAll<HTMLButtonElement>(".log-more") ?? [])];
    const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
    const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: buttons.length - 1 }[event.key];
    if (at < 0 || next === undefined) {
      return;
    }
    event.preventDefault();
    const target = buttons[Math.max(0, Math.min(buttons.length - 1, next))];
    target.focus();
    setCurrent(target.dataset.line ?? null);
  }

  const reachable = entries.some((entry) => entry.id === current) ? current : last;
  let day = "";
  return (
    <div className="log-lines-frame">
      <div
        ref={box}
        className={`log-lines${originColumn ? "" : " log-lines-one-origin"}${originBesideName ? " log-lines-origin-beside" : ""}`}
        role="region"
        aria-label="Lines"
        tabIndex={-1}
        onScroll={look}
        onKeyDown={onKeyDown}
      >
        <Above older={older} since={shown.since} onLoad={() => void reader.loadOlder()} />
        <ol>
          {entries.map((entry, index) => {
            const its = new Date(entry.time).toDateString();
            const starts = its !== day;
            day = its;
            return (
              <LogLine
                key={entry.id}
                entry={entry}
                startsDay={starts}
                follows={belongsTo(entry, entries[index - 1])}
                text={shown.text}
                open={openLines.has(entry.id)}
                reachable={entry.id === reachable}
                onToggle={toggle}
              />
            );
          })}
        </ol>
      </div>
      {view.atEnd ? null : (
        <button type="button" className="log-newest text-button" onClick={toEnd}>
          <Icon name="newest" size={16} />
          {view.arrived > 0 ? countOf(view.arrived, "new line") : "Newest"}
        </button>
      )}
    </div>
  );
}

type AboveProps = { older: LogViewState["older"]; since: LogQuery["since"]; onLoad: () => void };

function Above({ older, since, onLoad }: AboveProps) {
  if (older === "stopped" || older === "failed") {
    return (
      <p className="log-above">
        {older === "failed" ? "Older lines could not be loaded." : "The search stopped here. The log goes further back."}{" "}
        <button type="button" className="link-button" onClick={onLoad}>
          {older === "failed" ? "Try again" : "Look further back"}
        </button>
      </p>
    );
  }
  return (
    <p className="log-above">
      {older === "none" ? (since ? `Nothing older in the last ${spans[since]}` : "Start of this log") : "Loading older lines"}
    </p>
  );
}

type LogLineProps = {
  entry: LogEntry;
  startsDay: boolean;
  /** Belongs to the line before it. */
  follows: boolean;
  text: string;
  open: boolean;
  reachable: boolean;
  onToggle: (id: string) => void;
};

const levelWord = { error: "Error", warning: "Warning", info: "", debug: "" };

const LogLine = memo(function LogLine({ entry, startsDay, follows, text, open, reachable, onToggle }: LogLineProps) {
  const at = new Date(entry.time);
  const parts = splitMatches(open ? logText(entry.text) : logText(entry.text).replaceAll("\n", " "), text);
  return (
    <>
      {startsDay ? <li className="log-day">{dayFormat.format(at)}</li> : null}
      <li
        className={`log-line log-line-${follows ? "part" : entry.level}${open ? " log-line-open" : ""}`}
        onClick={() => {
          // The end of selecting text is a click as well.
          if (window.getSelection()?.isCollapsed !== false) {
            onToggle(entry.id);
          }
        }}
      >
        <time dateTime={entry.time} title={`${entry.time.replace("T", " ").replace("Z", "")} UTC`}>
          {timeFormat.format(at)}
        </time>
        <span className="log-level">{follows ? "" : levelWord[entry.level]}</span>
        <span className="log-from" title={displayText(entry.origin)}>
          {/* user@ and database are two pieces, so that an open line breaks between them. */}
          {(displayText(entry.origin).match(/[^@]+@?|@/g) ?? []).map((part, index) => (
            <span key={index}>{part}</span>
          ))}
        </span>
        <span className="log-text">
          {parts.map((part, index) => (index % 2 === 1 ? <mark key={index}>{part}</mark> : part))}
          {open && entry.cut ? <em className="log-cut">The rest of this line is too long to show here.</em> : null}
        </span>
        <button
          type="button"
          className="log-more"
          data-line={entry.id}
          tabIndex={reachable ? 0 : -1}
          aria-expanded={open}
          aria-label="Whole line"
          onClick={(event) => {
            event.stopPropagation();
            onToggle(entry.id);
          }}
        >
          <Icon name="chevron-right" size={14} />
        </button>
      </li>
    </>
  );
});

function LinesSkeleton() {
  return (
    <div className="log-skeleton" aria-hidden="true">
      {Array.from({ length: 14 }, (_, index) => (
        <span key={index} className="loading-line" />
      ))}
    </div>
  );
}
