import { useId, useRef, useState, type ReactNode } from "react";
import { withoutFirewall, type PostgresAccess } from "../../api/postgresAccess";
import { WhenStamp } from "../../components/AuditText";
import LoadProblem from "../../components/LoadProblem";
import NameText from "../../components/NameText";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import SettingRow from "../settings/SettingRow";
import AccessDialog, { NoFirewall, type AccessDraft } from "./AccessDialog";
import ByHand from "./ByHand";
import AccessMark from "./AccessMark";
import { containerNetwork, isEveryAddress, shortSource } from "./addresses";
import CloseAccessDialog from "./CloseAccessDialog";
import type { ServerAccess } from "./useServerAccess";

/** So many addresses show before the rest is asked for. */
const shownSources = 6;

type AccessSectionProps = {
  csrf: string;
  access: ServerAccess;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** Whether other computers may connect to PostgreSQL, and the way to change it. */
export default function AccessSection({ csrf, access, onNavigate, onSelectArticle }: AccessSectionProps) {
  const { state, silent } = access;
  const id = useId();
  const openerRef = useRef<HTMLElement | null>(null);
  const openRef = useRef<HTMLButtonElement | null>(null);
  const [dialog, setDialog] = useState<"open" | "close" | null>(null);
  /** What was asked for last, without the password. After a failure the form starts from it. */
  const [sent, setSent] = useState<AccessDraft | null>(null);

  function ask(which: "open" | "close", opener: HTMLElement) {
    if (!state?.applying) {
      openerRef.current = opener;
      setDialog(which);
    }
  }

  const about =
    state === null ? (
      silent ? null : (
        <>
          <span className="visually-hidden">Loading who may connect.</span>
          <span className="loading-line" aria-hidden="true" />
        </>
      )
    ) : state.available ? (
      <span role="status">
        <AccessMark state={state} /> <StateMeaning state={state} silent={silent} />
      </span>
    ) : (
      <>
        {state.failed === "not_managed"
          ? "The network settings of this PostgreSQL are not the ones Redgres wrote, so it leaves them alone."
          : "Redgres does not manage the network settings of this PostgreSQL, so it cannot open or close it."}{" "}
        {state.open ? "Other computers can reach it now. " : ""}
        <ByHand open={state.open} onSelectArticle={onSelectArticle} />
      </>
    );

  return (
    <div className="access" role="group" aria-labelledby={`${id}-name`}>
      <SettingRow id={id} name="Access from other computers" about={about} wide>
        {state?.available ? (
          // They stay while a change is made, so that nothing jumps and the focus has its place.
          <div className="form-actions">
            <button
              ref={openRef}
              type="button"
              className="text-button"
              aria-disabled={state.applying || undefined}
              onClick={(event) => ask("open", event.currentTarget)}
            >
              {state.open ? "Change" : "Open access"}
            </button>
            {state.open ? (
              <button
                type="button"
                className="text-button"
                aria-disabled={state.applying || undefined}
                onClick={(event) => ask("close", event.currentTarget)}
              >
                Close access
              </button>
            ) : null}
          </div>
        ) : null}
      </SettingRow>
      {state === null && silent ? (
        <LoadProblem text="Redgres could not find out whether other computers may connect." onRetry={access.askAgain} />
      ) : null}
      {state?.available && !state.applying && (state.failed || state.closed_because) ? (
        <Failure state={state} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
      ) : null}
      {state?.available && !state.applying && state.not_renewed_since ? (
        <p className="form-warning" role="alert">
          Redgres renews every hour who must not come in, but the last time was{" "}
          <WhenStamp value={state.not_renewed_since} brief />. Someone who was made an administrator of PostgreSQL after
          that can sign in from the addresses below. Check that PostgreSQL and PgBouncer run.{" "}
          <SeeLog name="Everything" onNavigate={onNavigate} />
        </p>
      ) : null}
      {state?.available && state.open ? <Facts state={state} onNavigate={onNavigate} /> : null}
      {dialog === "open" && state ? (
        <AccessDialog
          csrf={csrf}
          state={state}
          draft={state.failed ? sent : null}
          returnFocusRef={openerRef}
          onSent={(next, draft) => {
            setSent(draft);
            setDialog(null);
            access.accept(next);
          }}
          onCancel={() => setDialog(null)}
        />
      ) : null}
      {dialog === "close" && state ? (
        <CloseAccessDialog
          csrf={csrf}
          state={state}
          returnFocusRef={openerRef}
          onSent={(next) => {
            setSent(null);
            // The button that asked is gone once access is closed.
            openerRef.current = openRef.current;
            setDialog(null);
            access.accept(next);
          }}
          onCancel={() => setDialog(null)}
        />
      ) : null}
    </div>
  );
}

function StateMeaning({ state, silent }: { state: PostgresAccess; silent: boolean }) {
  if (state.applying) {
    if (silent) {
      return "The server does not answer yet. This page keeps asking.";
    }
    return state.open && state.asked !== "close"
      ? "Connections from computers that may no longer connect end. This can take a minute."
      : `${state.pooled_port ? "PostgreSQL and PgBouncer restart" : "PostgreSQL restarts"}, and open connections break for some seconds.`;
  }
  if (!state.open) {
    return "PostgreSQL answers programs on this server only.";
  }
  return isEveryAddress(state.sources)
    ? "Anyone on the internet can try to sign in as a project user."
    : "Project users can connect from there, always encrypted.";
}

function Facts({ state, onNavigate }: { state: PostgresAccess; onNavigate: (id: SectionId) => void }) {
  const ports = [state.direct_port, state.pooled_port].filter(Boolean);
  return (
    <>
      <dl className="access-facts" aria-busy={state.applying}>
        <div>
          <dt>Who may connect</dt>
          <dd>{isEveryAddress(state.sources) ? "Every address" : <Sources sources={state.sources} yours={state.your_address} />}</dd>
        </div>
        <div>
          <dt>Address of this server</dt>
          <dd>
            <span className="bidi-isolate identifier">
              <NameText value={state.address} />
            </span>
            <span className="access-detail">
              {state.pooled_port
                ? `Port ${state.direct_port} direct, ${state.pooled_port} pooled`
                : `Port ${state.direct_port}`}
            </span>
          </dd>
        </div>
        <div>
          <dt>Certificate</dt>
          <dd>
            {state.certificate === "trusted" ? (
              <>
                Trusted
                <span className="access-detail">
                  Programs can check that they reached this server, with <code>sslmode=verify-full</code>.
                </span>
              </>
            ) : (
              <>
                Self-signed
                <span className="access-detail">
                  Encrypts, but a program cannot tell this server from a false one.{" "}
                  <button type="button" className="doc-link" onClick={() => onNavigate("domain")}>
                    Connect a domain
                  </button>{" "}
                  for a trusted one.
                </span>
              </>
            )}
          </dd>
        </div>
      </dl>
      <p className="muted-copy access-hint">
        A computer on the list does not get through? The firewall of your hosting provider has to let{" "}
        {ports.length > 1 ? `ports ${ports.join(" and ")}` : `port ${ports[0]}`} pass as well.
      </p>
      {withoutFirewall(state) && !isEveryAddress(state.sources) ? (
        <p className="muted-copy access-hint">
          <NoFirewall />
        </p>
      ) : null}
    </>
  );
}

function Sources({ sources, yours }: { sources: string[]; yours: string }) {
  const [all, setAll] = useState(false);
  const listRef = useRef<HTMLUListElement | null>(null);
  const shown = all || sources.length <= shownSources + 1 ? sources : sources.slice(0, shownSources);
  return (
    <>
      <ul ref={listRef} className="access-sources" tabIndex={-1}>
        {shown.map(shortSource).map((source) => (
          <li key={source}>
            <span className="bidi-isolate identifier">{displayText(source)}</span>
            {source === yours ? <span className="muted-copy"> your address</span> : null}
            {source === containerNetwork ? <span className="muted-copy"> containers on this server</span> : null}
          </li>
        ))}
      </ul>
      {shown.length < sources.length ? (
        <button
          type="button"
          className="doc-link access-more"
          onClick={() => {
            setAll(true);
            // The button is gone afterwards.
            listRef.current?.focus({ preventScroll: true });
          }}
        >
          Show {sources.length - shown.length} more
        </button>
      ) : null}
    </>
  );
}

function SeeLog({ name, onNavigate }: { name: string; onNavigate: (id: SectionId) => void }) {
  return (
    <>
      The log <b>{name}</b> under{" "}
      <button type="button" className="doc-link" onClick={() => onNavigate("logs")}>
        Logs
      </button>{" "}
      says why.
    </>
  );
}

/**
 * What happened to the last request, or why Redgres closed access by itself, and what to
 * do. What is in force stands above it.
 */
function Failure({
  state,
  onNavigate,
  onSelectArticle,
}: {
  state: PostgresAccess;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
}) {
  const logs = (name: string) => <SeeLog name={name} onNavigate={onNavigate} />;
  // Nothing opens again when closing fails. What is still open needs another try.
  const again = "Other computers can still connect. Close access again.";
  const closing: Record<string, ReactNode> = state.open
    ? {
        postgres_failed: <>PostgreSQL did not close. {again} {logs("Database server")}</>,
        pgbouncer_failed: <>PostgreSQL is closed, but PgBouncer is not. {again} {logs("PgBouncer")}</>,
        other: <>Not everything closed. {again} {logs("Everything")}</>,
      }
    : {
        postgres_failed: <>Access is closed, but PostgreSQL reported an error. {logs("Database server")}</>,
        pgbouncer_failed: <>Access is closed, but PgBouncer reported an error. {logs("PgBouncer")}</>,
        firewall_failed:
          "Access is closed, but the firewall of this server still has the rules for it. They let nobody in now, and Redgres tries every hour to remove them.",
        other: <>Access is closed, but the server reported an error. {logs("Everything")}</>,
      };
  const tooManyRoles =
    "PostgreSQL has too many roles: the rules no longer have room to name all those that must not come in from outside.";
  const deleteRoles = (then: string) => (
    <>
      Delete the roles you did not make, then {then}.{" "}
      <button
        type="button"
        className="doc-link"
        onClick={() => onSelectArticle("postgres-connect", headingPlace("If Redgres closed access by itself"))}
      >
        How to find them
      </button>
    </>
  );
  const texts: Record<string, ReactNode> = {
    too_many_roles: (
      <>
        {tooManyRoles} So everything is as it was.{" "}
        {state.open ? "While that is so, Redgres closes access within the hour. " : ""}
        {deleteRoles("ask for the change again")}
      </>
    ),
    invalid_request: "The server did not accept the addresses, so nothing was changed. Check them before the next attempt.",
    too_late: "The server got to the last request too late, so it changed nothing. You can ask for it again.",
    postgres_failed: <>PostgreSQL did not start with the new settings, so the former ones are back. {logs("Database server")}</>,
    pgbouncer_failed: <>PgBouncer did not start with the new settings, so the former ones are back. {logs("PgBouncer")}</>,
    firewall_failed: (
      <>
        The firewall of this server did not take the new rules, so everything is as it was.{" "}
        <button
          type="button"
          className="doc-link"
          onClick={() => onSelectArticle("firewall-ports", headingPlace("Check what is open"))}
        >
          Look at the firewall
        </button>{" "}
        before the next attempt.
      </>
    ),
    no_answer: (
      <>
        The server did not answer the last request, so it was probably not carried out. What stands here was in force
        before it. Look at the log <b>Everything</b> under{" "}
        <button type="button" className="doc-link" onClick={() => onNavigate("logs")}>
          Logs
        </button>{" "}
        before the next attempt.
      </>
    ),
    other: <>The change did not work on the server, so everything is as it was. {logs("Everything")}</>,
  };
  const because: Record<string, ReactNode> = {
    too_many_roles: (
      <>
        {tooManyRoles} {deleteRoles("open access again")}
      </>
    ),
    not_managed: (
      <>
        Somebody changed the network settings of PostgreSQL by hand, so Redgres could no longer keep new administrators
        out. {logs("Everything")} Take the change back, then open access again.
      </>
    ),
    other: <>It could no longer keep new administrators out. {logs("Everything")}</>,
  };
  const shown = state.asked === "close" ? closing : texts;
  let text = shown[state.failed] ?? shown.other;
  if (state.failed === "no_answer") {
    text = texts.no_answer;
  } else if (state.closed_because) {
    text = (
      <>
        {state.open ? <>Redgres tried to close access by itself. {text} The reason: </> : "Redgres closed access by itself. "}
        {because[state.closed_because] ?? because.other}
      </>
    );
  }
  return (
    <p className="form-warning" role="alert">
      {text}
    </p>
  );
}
