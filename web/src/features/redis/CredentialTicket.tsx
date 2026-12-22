import { useEffect, useId, useRef, useState } from "react";
import { displayText } from "../../text/displayText";
import { copyText } from "../../text/copyText";
import CopyButton from "../../components/CopyButton";

export type ShownCredential = {
  username: string;
  password: string;
  masterPassword?: string;
  url?: string;
  directUrl?: string;
  pooledUrl?: string;
};

type CredentialTicketProps = {
  credential: ShownCredential;
  onDismiss: () => void;
  kind?: "redis" | "postgres" | "pgadmin";
  rotateWarning?: boolean;
  /** Why an action that opened the ticket did not finish, such as a blocked copy. */
  notice?: string;
};

export default function CredentialTicket({
  credential,
  onDismiss,
  kind = "redis",
  rotateWarning = false,
  notice = "",
}: CredentialTicketProps) {
  const titleId = useId();
  const titleRef = useRef<HTMLHeadingElement>(null);
  const [copyNotice, setCopyNotice] = useState<{ ok: boolean; label: string } | null>(null);
  const oneTime = kind === "redis";

  useEffect(() => {
    titleRef.current?.focus();
  }, []);

  // Closing the tab would lose the only copy of a one-time password.
  useEffect(() => {
    if (!oneTime) {
      return;
    }
    function onBeforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault();
    }
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [oneTime]);

  async function copy(label: string, value: string) {
    const ok = await copyText(value);
    setCopyNotice({ ok, label });
  }

  const postgres = kind === "postgres";
  const pgadmin = kind === "pgadmin";
  const identityLabel = pgadmin ? "Email" : "Username";
  const identityCopy = pgadmin ? "Copy email" : "Copy username";
  const title = pgadmin
    ? "This pgAdmin password is still saved."
    : postgres
      ? "This PostgreSQL password is still saved."
      : "This password is shown once. Copy it now.";
  const semantics = pgadmin
    ? "Redgres can show this login again from the server file."
    : postgres
      ? "Redgres can show this password again from the encrypted vault."
      : "Redgres cannot show this Redis password again after you close this ticket. If you lose it, rotate it.";

  const rows: { label: string; copyName: string; value: string }[] = [
    { label: identityLabel, copyName: identityCopy, value: credential.username },
    { label: "Password", copyName: "Copy password", value: credential.password },
  ];
  if (pgadmin && credential.masterPassword) {
    rows.push({ label: "Master password", copyName: "Copy master password", value: credential.masterPassword });
  }
  if (postgres) {
    if (credential.directUrl) {
      rows.push({ label: "Direct URL", copyName: "Copy Direct URL", value: credential.directUrl });
    }
    if (credential.pooledUrl) {
      rows.push({ label: "Pooled URL", copyName: "Copy Pooled URL", value: credential.pooledUrl });
    }
  } else if (credential.url) {
    rows.push({ label: "URL", copyName: "Copy URL", value: credential.url });
  }

  return (
    <section
      className={oneTime ? "credential-ticket credential-ticket-once" : "credential-ticket"}
      role="alertdialog"
      aria-labelledby={titleId}
    >
      <h2 id={titleId} ref={titleRef} tabIndex={-1}>
        {title}
      </h2>
      <p className="muted-copy">{semantics}</p>
      {rotateWarning ? (
        <p className="form-warning">
          Update every application using this project user. The previous password stops working.
        </p>
      ) : null}
      {notice ? (
        <p className="form-error" role="alert">
          {notice}
        </p>
      ) : null}
      <dl className="ticket-rows">
        {rows.map((row) => {
          const isUrl = row.label.endsWith("URL");
          return (
            <div key={row.label}>
              <dt>{row.label}</dt>
              <dd className="bidi-isolate identifier">
                {isUrl ? (
                  <span className="ticket-url" role="group" aria-label={row.label} tabIndex={0}>
                    {displayText(row.value)}
                  </span>
                ) : (
                  displayText(row.value)
                )}
              </dd>
              <CopyButton
                label={row.copyName}
                copied={copyNotice?.ok === true && copyNotice.label === row.label}
                onClick={() => void copy(row.label, row.value)}
              />
            </div>
          );
        })}
      </dl>
      {copyNotice?.ok ? (
        <p className="visually-hidden" role="status">
          {copyNotice.label} copied.
        </p>
      ) : null}
      {copyNotice && !copyNotice.ok ? (
        <p className="form-error" role="alert">
          The browser blocked the copy. Select the {copyNotice.label.toLowerCase()} above and copy it yourself.
        </p>
      ) : null}
      <div className="ticket-foot">
        <button type="button" className="primary-button" onClick={onDismiss}>
          I have copied it
        </button>
        <p className="muted-copy">What you copy stays in your computer&rsquo;s clipboard, outside Redgres.</p>
      </div>
    </section>
  );
}
