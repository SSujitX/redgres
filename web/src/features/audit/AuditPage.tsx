import { useEffect, useRef, useState, type RefObject } from "react";
import { errorMessage, fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { ActionText, ActorText, OutcomeText, RecordedText, WhenStamp } from "../../components/AuditText";
import Icon from "../../components/icons";
import type { SettingsPart } from "../../nav";
import { copyText } from "../../text/copyText";
import { displayText } from "../../text/displayText";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

const sessionExpired = "Your session has expired. Sign in again to continue.";
const badCursorRecovery = "This audit page could not be loaded. Return to the newest events.";
const storageUnavailable = "Control-plane storage is unavailable.";
const auditUnavailable = "Audit history is unavailable. Try again.";

export default function AuditPage({ onOpenSettings = () => {} }: { onOpenSettings?: (part: SettingsPart) => void }) {
  const [events, setEvents] = useState<AuditEvent[] | null>(null);
  const [error, setError] = useState("");
  const [badCursor, setBadCursor] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [nextCursor, setNextCursor] = useState("");
  const [cursors, setCursors] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const abortRef = useRef<AbortController | null>(null);
  const paged = useRef(false);
  const resultsRef = useRef<HTMLDivElement | null>(null);
  const gridRef = useRef<HTMLDivElement | null>(null);

  // A new page starts at its first row.
  useEffect(() => {
    if (gridRef.current) {
      gridRef.current.scrollTop = 0;
    }
    if (resultsRef.current && resultsRef.current.getBoundingClientRect().top < 0) {
      resultsRef.current.scrollIntoView({ block: "start" });
    }
  }, [events]);

  // The button that was pressed may have nothing left to do and be disabled. Then
  // focus moves to the results instead of being dropped on <body>.
  useEffect(() => {
    if (loading || !paged.current) {
      return;
    }
    paged.current = false;
    const active = document.activeElement;
    if (active === null || active === document.body || active.matches(":disabled")) {
      resultsRef.current?.focus({ preventScroll: true });
    }
  }, [loading]);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    void loadPage(undefined, controller);
    return () => {
      controller.abort();
    };
  }, []);

  async function loadPage(cursor: string | undefined, controller: AbortController) {
    // The rows stay until the next page arrives, so paging does not flash.
    setLoading(true);
    try {
      const result = await fetchAuditEvents(cursor, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.events)) {
        const more = result.body.has_more === true;
        const next = typeof result.body.next_cursor === "string" ? result.body.next_cursor : "";
        if (more && next === "") {
          setEvents(null);
          setHasMore(false);
          setNextCursor("");
          setBadCursor(false);
          setError(auditUnavailable);
          return;
        }
        setEvents(result.body.events);
        setHasMore(more);
        setNextCursor(more ? next : "");
        setBadCursor(false);
        setError("");
        return;
      }
      setEvents(null);
      setHasMore(false);
      setNextCursor("");
      if (result.status === 401) {
        setCursors([]);
        setBadCursor(false);
        setError(sessionExpired);
        return;
      }
      if (result.status === 400) {
        setBadCursor(true);
        setError(badCursorRecovery);
        return;
      }
      if (result.status === 503) {
        setBadCursor(false);
        setError(errorMessage(result.body, storageUnavailable));
        return;
      }
      setBadCursor(false);
      setError(errorMessage(result.body, auditUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setEvents(null);
      setHasMore(false);
      setNextCursor("");
      setBadCursor(false);
      setError(auditUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }

  function startLoad(cursor: string | undefined) {
    paged.current = true;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void loadPage(cursor, controller);
  }

  function goNewest() {
    setCursors([]);
    setBadCursor(false);
    startLoad(undefined);
  }

  function goOlder() {
    if (!hasMore || nextCursor === "") {
      return;
    }
    const next = nextCursor;
    setCursors((current) => [...current, next]);
    startLoad(next);
  }

  function goNewer() {
    const stack = cursors.slice(0, -1);
    setCursors(stack);
    startLoad(stack.length > 0 ? stack[stack.length - 1] : undefined);
  }

  // While a page loads, the buttons ignore presses but keep focus.
  const busy = loading || undefined;
  const newestEnabled = cursors.length > 0 || badCursor;
  const newerEnabled = !error && cursors.length > 0;
  const olderEnabled = !error && hasMore && nextCursor !== "";

  return (
    <article className="audit-page">
      <header className="page-header">
        <h1>Audit</h1>
        <p>
          Sign-ins, and changes made through this console or with an API key, newest first. The source address is that of
          the browser or the program. Through SSH it is 127.0.0.1.
        </p>
      </header>
      <div ref={resultsRef} className="audit-results" aria-busy={loading} tabIndex={-1}>
        <div className="audit-toolbar">
          <p className="metric" aria-hidden={events === null || events.length === 0}>
            {events !== null && events.length > 0
              ? `Page ${cursors.length + 1}, ${events.length === 1 ? "1 event" : `${events.length} events`}`
              : null}
          </p>
          <div className="audit-pager">
            <button
              type="button"
              className="text-button quiet-button"
              disabled={!newestEnabled}
              aria-disabled={busy}
              onClick={() => {
                if (!loading) {
                  goNewest();
                }
              }}
            >
              Newest
            </button>
            <button
              type="button"
              className="text-button"
              disabled={!newerEnabled}
              aria-disabled={busy}
              onClick={() => {
                if (!loading) {
                  goNewer();
                }
              }}
            >
              <Icon name="chevron-left" size={14} />
              Newer
            </button>
            <button
              type="button"
              className="text-button"
              disabled={!olderEnabled}
              aria-disabled={busy}
              onClick={() => {
                if (!loading) {
                  goOlder();
                }
              }}
            >
              Older
              <Icon name="chevron-right" size={14} />
            </button>
          </div>
          <button type="button" className="text-button audit-refresh" title="Refresh" onClick={goNewest}>
            <Icon name="refresh" size={16} />
            <span className="audit-refresh-label">Refresh</span>
          </button>
        </div>
        {loading ? (
          <p className="visually-hidden" role="status">
            Loading audit events.
          </p>
        ) : null}
        {error ? (
          <p className="form-warning" role="alert">
            {error}
          </p>
        ) : events === null ? (
          <AuditSkeleton />
        ) : events.length === 0 ? (
          <div className="audit-empty">
            <p role="status">No audit events.</p>
            <p className="muted-copy">Every sign-in and every change made through Redgres is recorded here.</p>
          </div>
        ) : (
          <AuditResults events={events} gridRef={gridRef} />
        )}
      </div>
      <p className="audit-note">
        The oldest entries are deleted after a while.{" "}
        <button type="button" className="doc-link" onClick={() => onOpenSettings("records")}>
          Change how long they stay
        </button>
      </p>
    </article>
  );
}

function AuditSkeleton() {
  return (
    <div className="audit-skeleton" aria-hidden="true">
      {Array.from({ length: 10 }, (_, index) => (
        <div key={index}>
          <span className="loading-line" />
          <span className="loading-line" />
          <span className="loading-line" />
        </div>
      ))}
    </div>
  );
}

function AuditResults({ events, gridRef }: { events: AuditEvent[]; gridRef: RefObject<HTMLDivElement | null> }) {
  const [copied, setCopied] = useState(false);
  return (
    <>
      <p className="visually-hidden" role="status">
        {copied ? "Request ID copied." : ""}
      </p>
      <div ref={gridRef} className="audit-grid-wrap">
        <table className="audit-grid">
          <caption className="visually-hidden">Audit events</caption>
          <thead>
            <tr>
              <th scope="col">When</th>
              <th scope="col">Actor</th>
              <th scope="col">Action</th>
              <th scope="col">Target</th>
              <th scope="col">Outcome</th>
              <th scope="col">Source address</th>
              <th scope="col">Request ID</th>
            </tr>
          </thead>
          <tbody>
            {events.map((event) => (
              <tr key={event.id}>
                <td>
                  <WhenStamp value={event.created_at ?? ""} />
                </td>
                <td className="audit-name">
                  <ActorText value={event.actor ?? ""} action={event.action ?? ""} />
                </td>
                <td>
                  <ActionText value={event.action ?? ""} />
                </td>
                <td className="audit-name">
                  <RecordedText value={event.target ?? ""} identifier />
                </td>
                <td>
                  <OutcomeText value={event.outcome ?? ""} />
                </td>
                <td>
                  <RecordedText value={event.client_ip ?? ""} identifier />
                </td>
                <td>
                  <RequestId value={event.request_id ?? ""} onCopied={setCopied} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ol className="audit-stack" aria-label="Audit events">
        {events.map((event) => (
          <li key={event.id}>
            <dl>
              <div className="audit-stack-action">
                <dt className="visually-hidden">Action</dt>
                <dd>
                  <ActionText value={event.action ?? ""} />
                </dd>
              </div>
              <div className="audit-stack-outcome">
                <dt className="visually-hidden">Outcome</dt>
                <dd>
                  <OutcomeText value={event.outcome ?? ""} />
                </dd>
              </div>
              <div>
                <dt>Target</dt>
                <dd>
                  <RecordedText value={event.target ?? ""} identifier />
                </dd>
              </div>
              <div>
                <dt>When</dt>
                <dd>
                  <WhenStamp value={event.created_at ?? ""} />
                </dd>
              </div>
              <div>
                <dt>Actor</dt>
                <dd>
                  <ActorText value={event.actor ?? ""} action={event.action ?? ""} />
                </dd>
              </div>
              <div>
                <dt>Source address</dt>
                <dd>
                  <RecordedText value={event.client_ip ?? ""} identifier />
                </dd>
              </div>
              <div>
                <dt>Request ID</dt>
                <dd>
                  <RequestId value={event.request_id ?? ""} onCopied={setCopied} />
                </dd>
              </div>
            </dl>
          </li>
        ))}
      </ol>
    </>
  );
}

/** The table shortens the ID on screen only: the full text stays in the page, and the button copies it. */
function RequestId({ value, onCopied }: { value: string; onCopied: (copied: boolean) => void }) {
  const [result, setResult] = useState<"" | "copied" | "blocked">("");
  const reset = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => () => clearTimeout(reset.current), []);

  if (value === "") {
    return <RecordedText value="" identifier />;
  }

  async function copy() {
    const ok = await copyText(value);
    setResult(ok ? "copied" : "blocked");
    onCopied(ok);
    clearTimeout(reset.current);
    reset.current = setTimeout(
      () => {
        setResult("");
        onCopied(false);
      },
      ok ? 1600 : 6000,
    );
  }

  return (
    <span className="request-id">
      <span className="bidi-isolate identifier" title={displayText(value)}>
        {displayText(value)}
      </span>
      <button
        type="button"
        className={result === "copied" ? "icon-button request-id-copied" : "icon-button"}
        aria-label="Copy request ID"
        title="Copy request ID"
        onClick={() => void copy()}
      >
        <Icon name={result === "copied" ? "check" : "copy"} size={15} />
      </button>
      {result === "blocked" ? (
        <span className="request-id-blocked" role="alert">
          The browser blocked the copy.
        </span>
      ) : null}
    </span>
  );
}
