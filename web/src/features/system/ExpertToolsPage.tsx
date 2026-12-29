import { useEffect, useRef, useState, type ReactNode } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import type { ExpertToolsStatus, ToolLinks } from "../../api/auth";
import { errorMessage, loadMessage } from "../../api/client";
import { revealPgAdminCredentials, type ExpertTool } from "../../api/tools";
import { ActionText, RecordedText, WhenStamp } from "../../components/AuditText";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import { RecentAuditSkeleton } from "../../components/RecentAudit";
import { returnFocus } from "../../hooks/useFocusTrap";
import type { SectionId } from "../../nav";
import { headingPlace } from "../docs/places";
import CredentialTicket, { type ShownCredential } from "../redis/CredentialTicket";
import { isAbortError, sessionExpired, useToolLaunch } from "./useToolLaunch";

const revealFailed = "The pgAdmin login is not set up.";
const activityMissing = "it is not known who opened this tool";
const toolActions = new Set(["tools.launch", "tools.pgadmin.reveal"]);
/** How far back the audit log is read, and how much of it is shown. */
const readEvents = 100;
const showEvents = 6;

type Fact = { label: string; value: ReactNode; detail: string };

type ToolText = {
  name: string;
  about: string;
  /** What the owner enters there the first time. */
  facts: (onNavigate: (id: SectionId) => void) => Fact[];
  /** The heading in the documentation that has every step. */
  steps: string;
};

const texts: Record<ExpertTool, ToolText> = {
  pgadmin: {
    name: "pgAdmin",
    about:
      "For your own SQL and the structure of tables. What you do there passes none of the checks of this console, and Audit does not record it.",
    facts: (onNavigate) => [
      { label: "Host", value: <span className="identifier">127.0.0.1</span>, detail: "pgAdmin runs on this server too." },
      { label: "Port", value: <span className="identifier">5432</span>, detail: "PostgreSQL itself, not the pooled port." },
      {
        label: "Database, user and password",
        value: <PageButton onClick={() => onNavigate("postgres")}>From Databases</PageButton>,
        detail: "pgAdmin may then do what your application may.",
      },
    ],
    steps: "Connect pgAdmin to a database",
  },
  redisinsight: {
    name: "Redis Insight",
    about:
      "For commands of your own, a live view of what reaches Redis, and special types of values. What you do there passes none of the checks of this console, and Audit does not record it.",
    facts: (onNavigate) => [
      { label: "Host", value: <span className="identifier">redgres-redis</span>, detail: "The name of Redis among the containers." },
      { label: "Port", value: <span className="identifier">6379</span>, detail: "Without TLS, because both run on this server." },
      {
        label: "User and password",
        value: <PageButton onClick={() => onNavigate("redis")}>From ACL users</PageButton>,
        detail: "Redis Insight then sees only what this user may.",
      },
    ],
    steps: "Connect Redis Insight to Redis",
  },
};

function PageButton({ onClick, children }: { onClick: () => void; children: string }) {
  return (
    <button type="button" className="doc-link" onClick={onClick}>
      {children}
    </button>
  );
}

type ExpertToolsPageProps = {
  /** The one tool this page is about. */
  tool: ExpertTool;
  csrf: string;
  toolLinks: ToolLinks;
  expertTools?: ExpertToolsStatus;
  onNavigate?: (id: SectionId) => void;
  onSelectArticle?: (id: string, place?: string) => void;
};

/** pgAdmin or Redis Insight: what it is for, the way in, and who used it. */
export default function ExpertToolsPage({
  tool,
  csrf,
  toolLinks,
  expertTools = {},
  onNavigate = () => {},
  onSelectArticle = () => {},
}: ExpertToolsPageProps) {
  const text = texts[tool];
  const [ticket, setTicket] = useState<ShownCredential | null>(null);
  const [revealing, setRevealing] = useState(false);
  const [events, setEvents] = useState<AuditEvent[] | null>(null);
  const [eventsError, setEventsError] = useState("");
  const revealAbort = useRef<AbortController | null>(null);
  const eventsAbort = useRef<AbortController | null>(null);
  const ticketRef = useRef<HTMLDivElement>(null);
  const revealRef = useRef<HTMLButtonElement>(null);
  const { opening, error, setError, open } = useToolLaunch(csrf, () => void loadEvents());

  const hasAddress = Boolean(toolLinks[tool]);
  const hasLogin = tool === "pgadmin";
  const canReveal = hasLogin && expertTools.pgadmin_login === true;
  const busy = opening !== null || revealing || ticket !== null;

  async function loadEvents() {
    eventsAbort.current?.abort();
    const controller = new AbortController();
    eventsAbort.current = controller;
    try {
      const result = await fetchAuditEvents({ limit: readEvents }, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.events)) {
        const ofTool = result.body.events.filter((event) => event.target === tool && toolActions.has(event.action ?? ""));
        setEvents(ofTool.slice(0, showEvents));
        setEventsError("");
        return;
      }
      if (result.status === 401) {
        setTicket(null);
        setEvents(null);
      }
      setEventsError(loadMessage(result, activityMissing));
    } catch (err) {
      if (!controller.signal.aborted && !isAbortError(err)) {
        setEventsError(loadMessage(null, activityMissing));
      }
    }
  }

  // Read once, after each use, and when the reader comes back from the tab of the tool.
  useEffect(() => {
    void loadEvents();
    function onVisibility() {
      if (document.visibilityState === "visible") {
        void loadEvents();
      }
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      eventsAbort.current?.abort();
      revealAbort.current?.abort();
    };
  // eslint-disable-next-line react-hooks/exhaustive-deps -- a tool has a page of its own
  }, []);

  const ticketOpen = ticket !== null;
  // To the login, and afterwards back to the button it came from.
  useEffect(() => {
    if (ticketOpen) {
      returnFocus(ticketRef.current);
      // eslint-disable-next-line react-hooks/exhaustive-deps -- the button that is there afterwards
      return () => returnFocus(revealRef.current);
    }
  }, [ticketOpen]);

  async function reveal() {
    if (busy) {
      return;
    }
    setError("");
    const controller = new AbortController();
    revealAbort.current = controller;
    setRevealing(true);
    try {
      const { status, body } = await revealPgAdminCredentials(csrf, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (status === 401) {
        setError(sessionExpired);
        return;
      }
      if (status === 200 && typeof body.email === "string" && body.email && typeof body.password === "string" && body.password) {
        setTicket({
          username: body.email,
          password: body.password,
          masterPassword: typeof body.master_password === "string" && body.master_password ? body.master_password : undefined,
        });
        void loadEvents();
        return;
      }
      setError(errorMessage(body, revealFailed));
    } catch (err) {
      if (!controller.signal.aborted && !isAbortError(err)) {
        setError(revealFailed);
      }
    } finally {
      if (!controller.signal.aborted) {
        setRevealing(false);
      }
    }
  }

  return (
    <article className="tool-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>{text.name}</h1>
            <p>{text.about}</p>
          </div>
          {canReveal || hasAddress ? (
            <div className="form-actions">
              {canReveal ? (
                <button
                  ref={revealRef}
                  type="button"
                  className="text-button"
                  disabled={busy}
                  aria-busy={revealing}
                  onClick={() => void reveal()}
                >
                  <span className="steady-label" data-longest="Reveal login">
                    {revealing ? "Revealing" : "Reveal login"}
                  </span>
                </button>
              ) : null}
              {hasAddress ? (
                <button
                  type="button"
                  className="primary-button"
                  disabled={busy}
                  aria-busy={opening !== null}
                  onClick={() => void open(tool)}
                >
                  Open {text.name}
                  {opening ? <Icon name="spinner" size={16} className="spinner" /> : <Icon name="external" size={16} />}
                </button>
              ) : null}
            </div>
          ) : null}
        </div>
      </header>
      {error ? (
        <p className="form-warning" role="alert">
          {error}
        </p>
      ) : null}
      {ticket ? (
        <div ref={ticketRef}>
          <CredentialTicket kind="pgadmin" credential={ticket} onDismiss={() => setTicket(null)} />
        </div>
      ) : null}
      {hasAddress ? null : (
        <section className="tool-missing" aria-labelledby="tool-missing">
          <h2 id="tool-missing">{text.name} has no address yet</h2>
          <p>Set up Domain &amp; Network first. {text.name} opens on a host name of its own.</p>
          <button type="button" className="primary-button" onClick={() => onNavigate("domain")}>
            Set up Domain &amp; Network
          </button>
        </section>
      )}
      <section className="tool-section" aria-labelledby="tool-start">
        <h2 id="tool-start">The first time</h2>
        <p className="muted-copy">
          {text.name} starts empty. Enter these values there once.{" "}
          <button type="button" className="doc-link" onClick={() => onSelectArticle("expert-tools", headingPlace(text.steps))}>
            See every step
          </button>
        </p>
        <dl className="tool-facts">
          {text.facts(onNavigate).map((fact) => (
            <div key={fact.label}>
              <dt>{fact.label}</dt>
              <dd>{fact.value}</dd>
              <dd className="tool-fact-detail">{fact.detail}</dd>
            </div>
          ))}
        </dl>
        {hasLogin && !canReveal ? (
          <p className="tool-note muted-copy">
            Redgres has no login for pgAdmin on this server, so it cannot show one here.
          </p>
        ) : null}
      </section>
      <section className="tool-section" aria-labelledby="tool-recent">
        <h2 id="tool-recent">Recent activity</h2>
        {eventsError ? (
          <LoadProblem
            text={eventsError}
            onRetry={() => {
              setEventsError("");
              void loadEvents();
            }}
          />
        ) : null}
        {events === null && !eventsError ? <RecentAuditSkeleton rows={3} label="Loading recent activity." /> : null}
        {events?.length === 0 && !eventsError ? (
          <p className="muted-copy">{text.name} was not opened recently.</p>
        ) : null}
        {events && events.length > 0 ? (
          <ol className="recent-audit tool-events">
            {events.map((event) => (
              <li key={event.id} className="recent-audit-item">
                <ActionText value={event.action ?? ""} />
                <span className="recent-audit-target">
                  <span className="tool-event-from">from</span> <RecordedText value={event.client_ip ?? ""} address />
                </span>
                <WhenStamp value={event.created_at ?? ""} />
              </li>
            ))}
          </ol>
        ) : null}
      </section>
    </article>
  );
}
