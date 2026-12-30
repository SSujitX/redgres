import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { UrlReach } from "../../api/postgresAccess";
import { displayText } from "../../text/displayText";
import { copyRefused, copyText } from "../../text/copyText";
import CopyButton from "../../components/CopyButton";
import NameText from "../../components/NameText";
import { LeaveQuestion, useOneTime } from "../../components/OneTime";
import UrlReachNote from "../../components/UrlReachNote";

export type ShownCredential = {
  username: string;
  password: string;
  masterPassword?: string;
  url?: string;
  /** For containers that were joined to the network of Redis. */
  containersUrl?: string;
  directUrl?: string;
  pooledUrl?: string;
  /** From where the URLs work. */
  reach?: UrlReach;
  /** Redgres did not save the password, so this is the only time it is shown. */
  oneTime?: boolean;
  /** Redgres could not ask PostgreSQL whether the password still works. */
  unchecked?: boolean;
};

type Row = {
  label: string;
  copyName: string;
  value: string;
  about?: string;
  /** What it is in a sentence, where the label says who it is for. */
  said?: string;
};

type CredentialTicketProps = {
  credential: ShownCredential;
  onDismiss: () => void;
  /** Clears a one-time password when the owner leaves without it. */
  onLeave?: () => void;
  /** Goes to where other computers can be let in. */
  onElsewhere?: () => void;
  /** Goes to what a program in a container needs. */
  onContainer?: () => void;
  /** Chooses for which programs the URLs are written. It calls what it is given when it copied something itself. */
  urlChoice?: (onLineCopied: () => void) => ReactNode;
  kind?: "redis" | "postgres" | "pgadmin";
  rotateWarning?: boolean;
  /** Why an action that opened the ticket did not finish, such as a blocked copy. */
  notice?: string;
};

export default function CredentialTicket({
  credential,
  onDismiss,
  onLeave = onDismiss,
  onElsewhere = () => {},
  onContainer,
  urlChoice,
  kind = "redis",
  rotateWarning = false,
  notice = "",
}: CredentialTicketProps) {
  const titleId = useId();
  const titleRef = useRef<HTMLHeadingElement>(null);
  const [copyNotice, setCopyNotice] = useState<{ ok: boolean; label: string } | null>(null);
  const [passwordCopied, setPasswordCopied] = useState(false);
  const oneTime = credential.oneTime === true;
  const { question, stay, leave } = useOneTime(oneTime, passwordCopied, onLeave);

  useEffect(() => {
    titleRef.current?.focus();
  }, []);

  // The clipboard has the other form.
  useEffect(() => setCopyNotice(null), [credential.directUrl]);

  async function copy(label: string, value: string) {
    const ok = await copyText(value);
    setCopyNotice({ ok, label });
    if (ok && value.includes(credential.password)) {
      setPasswordCopied(true);
    }
  }

  const postgres = kind === "postgres";
  const pgadmin = kind === "pgadmin";
  const identityLabel = pgadmin ? "E-mail" : "Username";
  const identityCopy = pgadmin ? "Copy e-mail" : "Copy username";
  const title = pgadmin ? (
    "pgAdmin login"
  ) : oneTime ? (
    "This password is shown once. Copy it now."
  ) : (
    <>
      Connect as{" "}
      <span className="bidi-isolate identifier">
        <NameText value={credential.username} />
      </span>
    </>
  );
  const semantics = pgadmin
    ? "Redgres can show this login again from the server file."
    : oneTime
      ? "Redgres could not save this password, so it cannot show it again after you close this ticket. If you lose it, rotate it."
      : "Redgres can show this password again from the encrypted vault.";

  const urls: Row[] = [];
  if (postgres && credential.directUrl) {
    urls.push({
      label: "Direct URL",
      copyName: "Copy Direct URL",
      value: credential.directUrl,
      about: "For migrations and long sessions",
    });
  }
  if (postgres && credential.pooledUrl) {
    urls.push({
      label: "Pooled URL",
      copyName: "Copy Pooled URL",
      value: credential.pooledUrl,
      about: "For short web app requests",
    });
  }
  if (!postgres && credential.url && !credential.containersUrl) {
    urls.push({ label: "URL", copyName: "Copy URL", value: credential.url });
  }
  if (!postgres && credential.url && credential.containersUrl) {
    urls.push(
      {
        label: "Programs on this server",
        copyName: "Copy URL for programs",
        said: "URL for programs",
        value: credential.url,
        about: "Everything outside Docker",
      },
      {
        label: "Containers on this server",
        copyName: "Copy URL for containers",
        said: "URL for containers",
        value: credential.containersUrl,
        about: "On a network with Redis",
      },
    );
  }
  const parts: Row[] = [
    { label: identityLabel, copyName: identityCopy, value: credential.username },
    { label: "Password", copyName: "Copy password", value: credential.password },
  ];
  if (pgadmin && credential.masterPassword) {
    parts.push({ label: "Master password", copyName: "Copy master password", value: credential.masterPassword });
  }

  function copyButton(row: Row) {
    const said = row.said ?? row.label;
    return (
      <dd className="ticket-copy">
        <CopyButton label={row.copyName} copied={copyNotice?.ok === true && copyNotice.label === said} onClick={() => void copy(said, row.value)} />
      </dd>
    );
  }

  return (
    <section className={oneTime ? "credential-ticket credential-ticket-once" : "credential-ticket"} role="alertdialog" aria-labelledby={titleId}>
      <h2 id={titleId} ref={titleRef} tabIndex={-1}>
        {title}
      </h2>
      <p className="muted-copy">{semantics}</p>
      {rotateWarning ? (
        <p className="form-warning">Update every application using this {postgres ? "project" : "ACL"} user. The previous password stops working.</p>
      ) : null}
      {credential.unchecked ? <p className="form-warning">Redgres could not check whether PostgreSQL still accepts this password.</p> : null}
      {notice ? (
        <p className="form-error" role="alert">
          {notice}
        </p>
      ) : null}
      {urls.length > 0 ? (
        <>
          <dl className="ticket-rows ticket-urls">
            {urls.map((row) => (
              <div key={row.label}>
                <dt>{row.label}</dt>
                {row.about ? <dd className="ticket-about muted-copy">{row.about}</dd> : null}
                <dd className="ticket-value bidi-isolate identifier">
                  <span className="ticket-url" role="group" aria-label={row.label} tabIndex={0}>
                    {displayText(row.value)}
                  </span>
                </dd>
                {copyButton(row)}
              </div>
            ))}
          </dl>
          {urlChoice?.(() => setCopyNotice(null))}
          <UrlReachNote
            engine={postgres ? "postgres" : "redis"}
            count={urls.length}
            containers={!postgres && urls.length > 1}
            reach={credential.reach}
            onElsewhere={onElsewhere}
            onContainer={onContainer}
          />
        </>
      ) : null}
      <dl className="ticket-rows">
        {parts.map((row) => (
          <div key={row.label}>
            <dt>{row.label}</dt>
            <dd className="ticket-value bidi-isolate identifier">
              {row.value === credential.username ? <NameText value={row.value} /> : displayText(row.value)}
            </dd>
            {copyButton(row)}
          </div>
        ))}
      </dl>
      {copyNotice?.ok ? (
        <p className="visually-hidden" role="status">
          {copyNotice.label} copied.
        </p>
      ) : null}
      {copyNotice && !copyNotice.ok ? (
        <p className="form-error" role="alert">
          {copyRefused} Select the {copyNotice.label.replace(/^[A-Z](?=[a-z])/, (first) => first.toLowerCase())} above and copy it yourself.
        </p>
      ) : null}
      {question ? <LeaveQuestion id={`${titleId}-leave`} what="password" titleRef={titleRef} onStay={stay} onLeave={leave} /> : null}
      <div className="ticket-foot" hidden={question !== null}>
        <button type="button" className="primary-button" onClick={onDismiss}>
          {oneTime ? "I have copied it" : "Done"}
        </button>
        <p className="muted-copy">What you copy stays in your computer&rsquo;s clipboard, outside Redgres.</p>
      </div>
    </section>
  );
}
