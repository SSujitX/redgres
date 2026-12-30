import { useEffect, useRef, useState } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { fetchPostgresStatus, followPostgresDatabases } from "../../api/postgres";
import { fetchRedisStatus } from "../../api/redis";
import { loadMessage } from "../../api/client";
import type { Finding, StatusComponent } from "../../api/status";
import type { SignInBefore, ToolLinks } from "../../api/auth";
import { isPrivateConnection } from "../../connection";
import type { SectionId, SettingsPart, UpdatesPart } from "../../nav";
import { RedgresMark } from "../../components/BrandLogo";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import RecentAudit, { RecentAuditSkeleton } from "../../components/RecentAudit";
import { ServiceMarkIcon } from "../../components/ServiceRow";
import { indexById, presentation, SERVICES, StateText, type Tone } from "../../components/serviceStatus";
import FindingsList from "../alerts/FindingsList";
import RestoredServer from "../backups/RestoredServer";
import ServerLine from "../server/ServerLine";
import ExpertToolsSection from "../system/ExpertToolsSection";
import {
  databaseTotals,
  hasDetail,
  noAnswer,
  poolerDetail,
  postgresDetail,
  redisDetail,
  ServiceFacts,
  unknownTotals,
  withTotals,
  type DatabaseTotals,
  type DetailedService,
  type ServiceDetail,
} from "./serviceDetail";
import { LastSignIn, PasswordKnown } from "./LastSignIn";
import Wiring, { type WireState } from "./Wiring";

const [HUB, ...NODES] = SERVICES;

const auditMissing = "the last events cannot be shown";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

export default function OverviewPage({
  csrf = "",
  toolLinks = {},
  signInBefore = null,
  onChangePassword = () => {},
  onNavigate,
  onOpenSettings = () => {},
  onOpenUpdates = () => {},
  onSelectArticle = () => {},
  statusComponents = null,
  findings = [],
  statusError = "",
  statusLoading = true,
  onRefreshStatus,
}: {
  csrf?: string;
  toolLinks?: ToolLinks;
  signInBefore?: SignInBefore | null;
  onChangePassword?: () => void;
  onNavigate?: (section: SectionId) => void;
  onOpenSettings?: (part: SettingsPart) => void;
  onOpenUpdates?: (part: UpdatesPart) => void;
  onSelectArticle?: (id: string, place?: string) => void;
  statusComponents?: StatusComponent[] | null;
  /** What needs the owner, from the same answer. */
  findings?: Finding[];
  statusError?: string;
  statusLoading?: boolean;
  onRefreshStatus?: () => void;
}) {
  const [details, setDetails] = useState<Record<DetailedService, ServiceDetail>>({
    postgres_direct: { kind: "none" },
    pgbouncer: { kind: "none" },
    redis: { kind: "none" },
  });
  const [auditEvents, setAuditEvents] = useState<AuditEvent[] | null>(null);
  const [auditError, setAuditError] = useState("");
  const [auditLoading, setAuditLoading] = useState(true);
  const [totals, setTotals] = useState<DatabaseTotals | null>(null);
  const [detailsLoading, setDetailsLoading] = useState(true);
  const [serverAsked, setServerAsked] = useState(0);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    void loadSupplementary(controller);
    return () => {
      controller.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the page opens
  }, []);

  async function loadAudit(controller: AbortController) {
    // As with the status above, the rows stay until the next answer arrives.
    setAuditLoading(true);
    setAuditError("");
    try {
      const result = await fetchAuditEvents({ limit: 8 }, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.events)) {
        setAuditEvents(result.body.events);
        setAuditError("");
        return;
      }
      setAuditEvents(null);
      setAuditError(loadMessage(result, auditMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setAuditEvents(null);
      setAuditError(loadMessage(null, auditMissing));
    } finally {
      if (!controller.signal.aborted) {
        setAuditLoading(false);
      }
    }
  }

  async function loadPostgresDetails(controller: AbortController) {
    let found: Pick<typeof details, "postgres_direct" | "pgbouncer"> = { postgres_direct: noAnswer, pgbouncer: noAnswer };
    try {
      const { status, body } = await fetchPostgresStatus({ signal: controller.signal });
      if (status === 200) {
        found = { postgres_direct: postgresDetail(body), pgbouncer: poolerDetail(body.pooled) };
      }
    } catch {
      // The page says that the figures are missing.
    }
    if (controller.signal.aborted) {
      return;
    }
    setDetails((before) => ({ ...before, ...found }));
    if (found.postgres_direct.kind === "ok") {
      void loadTotals(controller);
    }
  }

  // PostgreSQL adds up the files for this, which takes a while on a busy disk. The
  // other figures do not wait for it.
  async function loadTotals(controller: AbortController) {
    let found = unknownTotals;
    try {
      await followPostgresDatabases(controller.signal, ({ status, body }) => {
        found = status === 200 && body.sizes_pending !== true ? databaseTotals(body) : unknownTotals;
      });
    } catch {
      // As above.
    }
    if (!controller.signal.aborted) {
      setTotals(found);
    }
  }

  async function loadRedisDetails(controller: AbortController) {
    let found = noAnswer;
    try {
      const { status, body } = await fetchRedisStatus({ signal: controller.signal });
      if (status === 200) {
        found = redisDetail(body);
      }
    } catch {
      // As above.
    }
    if (!controller.signal.aborted) {
      setDetails((before) => ({ ...before, redis: found }));
    }
  }

  async function loadSupplementary(controller: AbortController) {
    setDetailsLoading(true);
    void loadAudit(controller);
    await Promise.all([loadPostgresDetails(controller), loadRedisDetails(controller)]);
    if (!controller.signal.aborted) {
      setDetailsLoading(false);
    }
  }

  function refresh() {
    onRefreshStatus?.();
    setServerAsked((count) => count + 1);
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void loadSupplementary(controller);
  }

  const byId = indexById(statusComponents);
  // The warning at the top says it already, with the way to a new password.
  const passwordKnown = signInBefore !== null && signInBefore.hadPassword > 0;
  const showCards = !statusError && statusComponents !== null;
  const showRecentAudit = !statusError;
  const waiting = statusComponents === null && !statusError;
  const showQuickCreate = waiting || (showCards && byId.get("postgres_direct")?.state === "ok");

  const toneOf = (id: string) => presentation(byId.get(id)?.state);

  return (
    <article className="overview">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Overview</h1>
            <p>{showCards ? summary(byId) : waiting ? "Checking everything that is set up on this server." : "Is everything on this server reachable?"}</p>
          </div>
          <button type="button" className="text-button" onClick={refresh}>
            <Icon name="refresh" size={16} />
            Refresh
          </button>
        </div>
      </header>
      {onNavigate && !isPrivateConnection() ? (
        <p className="form-warning">
          This address is not encrypted, so a password you type or reveal here could be read on its way. Use{" "}
          <button type="button" className="doc-link" onClick={() => onNavigate("domain")}>
            your own domain
          </button>{" "}
          instead.
        </p>
      ) : null}
      {signInBefore && passwordKnown ? <PasswordKnown last={signInBefore} onChangePassword={onChangePassword} /> : null}
      {statusError ? <LoadProblem text={statusError} onRetry={refresh} /> : null}
      {onNavigate ? (
        <RestoredServer
          asked={serverAsked}
          onNavigate={onNavigate}
          onOpenSettings={onOpenSettings}
          onOpenUpdates={onOpenUpdates}
          onSelectArticle={onSelectArticle}
        />
      ) : null}
      {onNavigate ? (
        <FindingsList
          findings={passwordKnown ? findings.filter(({ id }) => id !== "password_known") : findings}
          onNavigate={onNavigate}
          onOpenSettings={onOpenSettings}
          onOpenUpdates={onOpenUpdates}
        />
      ) : null}
      {waiting ? (
        <p className="visually-hidden" role="status">
          Loading component status.
        </p>
      ) : null}
      {waiting || showCards ? (
        // Everything but the answers is known, so nothing moves when they arrive.
        <Wiring states={waiting ? null : NODES.map((node) => wireState(toneOf(node.id).tone))}>
          <ul className="status-map" aria-busy={!waiting && (statusLoading || detailsLoading)} inert={waiting}>
            <li className="status-hub" aria-label={waiting ? undefined : `${HUB.title}: ${toneOf(HUB.id).text}`}>
              <span data-wire-hub="" className="status-hub-mark">
                <RedgresMark size={31} />
              </span>
              <div className="status-hub-copy">
                <h2>{HUB.title}</h2>
                <p className="muted-copy">{HUB.about}</p>
                {waiting ? <StateLoading /> : <StateText {...toneOf(HUB.id)} />}
              </div>
            </li>
            {NODES.map((node) => {
              const { text, tone } = toneOf(node.id);
              return (
                <li
                  key={node.id}
                  className={node.mark === "postgres" || node.mark === "redis" ? `status-node status-card-${node.mark}` : "status-node"}
                  aria-label={waiting ? undefined : `${node.title}: ${text}`}
                >
                  <div className="status-node-head" data-wire-node="">
                    <span className="status-node-mark">
                      <ServiceMarkIcon mark={node.mark} />
                    </span>
                    <div className="status-node-title">
                      <h2>{node.title}</h2>
                      <p className="muted-copy">{node.about}</p>
                    </div>
                    {waiting ? <StateLoading /> : <StateText text={text} tone={tone} />}
                  </div>
                  {hasDetail(node.id) && (details[node.id].kind !== "none" || waiting || tone === "ok") ? (
                    <ServiceFacts
                      id={node.id}
                      headlineTone={tone}
                      detail={node.id === "postgres_direct" ? withTotals(details[node.id], totals) : details[node.id]}
                    />
                  ) : null}
                  {node.id === "tool_links" ? <ExpertToolsSection csrf={csrf} toolLinks={toolLinks} /> : null}
                </li>
              );
            })}
          </ul>
        </Wiring>
      ) : null}
      {onNavigate && (waiting || showCards) ? <ServerLine asked={serverAsked} onNavigate={onNavigate} /> : null}
      <div className="overview-lower">
        {showRecentAudit ? (
          <section className="overview-recent-audit">
            <h2>Recent audit</h2>
            {signInBefore && onNavigate ? <LastSignIn last={signInBefore} onNavigate={onNavigate} /> : null}
            {auditError ? (
              <LoadProblem text={auditError} onRetry={() => void loadAudit(abortRef.current ?? new AbortController())} />
            ) : auditLoading && auditEvents === null ? (
              <RecentAuditSkeleton rows={8} label="Loading recent audit." />
            ) : auditEvents !== null && auditEvents.length === 0 ? (
              <p className="muted-copy" role="status">
                No audit events.
              </p>
            ) : auditEvents !== null && auditEvents.length > 0 ? (
              <RecentAudit events={auditEvents} busy={auditLoading} />
            ) : null}
          </section>
        ) : null}
        {onNavigate && showQuickCreate ? (
          <section
            className="overview-quick-create"
            // Its place is kept, but nothing is offered before PostgreSQL has answered.
            style={waiting ? { visibility: "hidden" } : undefined}
            aria-labelledby="overview-quick-create-title"
          >
            <h2 id="overview-quick-create-title">Quick create</h2>
            <p className="muted-copy">A new database comes with its own user, password and connection URL.</p>
            <button type="button" className="primary-button" onClick={() => onNavigate("postgres-create")}>
              Create database
            </button>
          </section>
        ) : null}
      </div>
    </article>
  );
}

function wireState(tone: Tone): WireState {
  return tone === "ok" ? "ok" : tone === "unavailable" ? "down" : "off";
}

/** Says only what the status check proved. */
function summary(byId: Map<string, StatusComponent>): string {
  const down = [HUB, ...NODES].filter((item) => presentation(byId.get(item.id)?.state).tone === "unavailable");
  if (down.length === 0) {
    return "Everything that is set up answered the last check.";
  }
  const names = down.map((item) => item.title);
  const list = names.length === 1 ? names[0] : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  // One that is full or starting does answer, but with a refusal.
  const silent = down.some((item) => byId.get(item.id)?.reason === "unreachable" || byId.get(item.id)?.reason === undefined);
  return `${list} ${silent ? "did not answer" : "refused"} the last check. The rest keeps working.`;
}

function StateLoading() {
  return <span className="loading-line state-loading" />;
}
