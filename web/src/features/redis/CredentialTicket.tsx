import { useEffect, useId, useRef, useState } from "react";
import { displayText } from "../../text/displayText";
import { copyText } from "../../text/copyText";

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
};

export default function CredentialTicket({
  credential,
  onDismiss,
  kind = "redis",
  rotateWarning = false,
}: CredentialTicketProps) {
  const titleId = useId();
  const titleRef = useRef<HTMLHeadingElement>(null);
  const [copyNotice, setCopyNotice] = useState<{ ok: boolean; text: string } | null>(null);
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
    setCopyNotice(
      ok
        ? { ok, text: `${label} copied.` }
        : { ok, text: `The browser blocked the copy. Select the ${label.toLowerCase()} above and copy it yourself.` },
    );
  }

  const postgres = kind === "postgres";
  const pgadmin = kind === "pgadmin";
  const identityLabel = pgadmin ? "Email" : "Username";
  const identityCopy = pgadmin ? "Copy email" : "Copy username";
  const title = pgadmin
    ? "This pgAdmin password is still saved."
    : postgres
      ? "This PostgreSQL password is still saved."
      : "This Redis password is shown now.";
  const semantics = pgadmin
    ? "Redgres can show this login again from the server file. It is not a one-time Redis credential."
    : postgres
      ? "Redgres can show this password again from the encrypted vault. It is not a one-time Redis credential."
      : "This is a one-time Redis credential. Redgres cannot show the password again after you dismiss this ticket.";

  return (
    <section className="credential-ticket" role="alertdialog" aria-labelledby={titleId}>
      <h2 id={titleId} ref={titleRef} tabIndex={-1}>
        {title}
      </h2>
      <p className="muted-copy">{semantics}</p>
      {rotateWarning ? (
        <p className="form-warning">
          Update every application using this project user. The previous password stops working.
        </p>
      ) : null}
      <dl className="fact-list">
        <div>
          <dt>{identityLabel}</dt>
          <dd className="bidi-isolate identifier">{displayText(credential.username)}</dd>
          <button type="button" className="text-button" onClick={() => void copy(identityLabel, credential.username)}>
            {identityCopy}
          </button>
        </div>
        <div>
          <dt>Password</dt>
          <dd className="bidi-isolate identifier">{displayText(credential.password)}</dd>
          <button type="button" className="text-button" onClick={() => void copy("Password", credential.password)}>
            Copy password
          </button>
        </div>
        {pgadmin && credential.masterPassword ? (
          <div>
            <dt>Master password</dt>
            <dd className="bidi-isolate identifier">{displayText(credential.masterPassword)}</dd>
            <button type="button" className="text-button" onClick={() => void copy("Master password", credential.masterPassword ?? "")}>
              Copy master password
            </button>
          </div>
        ) : null}
        {postgres ? (
          <>
            {credential.directUrl ? (
              <div>
                <dt>Direct URL</dt>
                <dd className="bidi-isolate identifier">{displayText(credential.directUrl)}</dd>
                <button type="button" className="text-button" onClick={() => void copy("Direct URL", credential.directUrl ?? "")}>
                  Copy Direct URL
                </button>
              </div>
            ) : null}
            {credential.pooledUrl ? (
              <div>
                <dt>Pooled URL</dt>
                <dd className="bidi-isolate identifier">{displayText(credential.pooledUrl)}</dd>
                <button type="button" className="text-button" onClick={() => void copy("Pooled URL", credential.pooledUrl ?? "")}>
                  Copy Pooled URL
                </button>
              </div>
            ) : null}
          </>
        ) : credential.url ? (
          <div>
            <dt>URL</dt>
            <dd className="bidi-isolate identifier">{displayText(credential.url)}</dd>
            <button type="button" className="text-button" onClick={() => void copy("URL", credential.url ?? "")}>
              Copy URL
            </button>
          </div>
        ) : null}
      </dl>
      {copyNotice ? (
        <p className={copyNotice.ok ? "muted-copy" : "form-error"} role={copyNotice.ok ? "status" : "alert"}>
          {copyNotice.text}
        </p>
      ) : null}
      <p className="form-warning">
        Copied values remain in the operating system clipboard history outside Redgres control.
      </p>
      <button type="button" className="primary-button" onClick={onDismiss}>
        I have copied it — dismiss
      </button>
    </section>
  );
}
