import { useId, useRef, useState, type RefObject } from "react";
import { errorMessage, setDomainToken } from "../../api/domain";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import PasswordField from "../../components/PasswordField";
import { displayText } from "../../text/displayText";

export const maxTokenLength = 512;

const createTokenLink = "https://dash.cloudflare.com/profile/api-tokens";

/** What Cloudflare calls the rights that Redgres needs, in the order of its form. */
export const CLOUDFLARE_TOKEN_PERMISSIONS = [
  "Account · Cloudflare Tunnel · Edit",
  "Account · Access: Apps and Policies · Edit",
  "Zone · Zone · Read",
  "Zone · DNS · Edit",
] as const;

/** Where a token is made and what it has to be able to do. */
export function TokenHelp({ zone = "" }: { zone?: string }) {
  return (
    <div className="token-help">
      <p>
        <a href={createTokenLink} target="_blank" rel="noreferrer">
          Create a custom token in Cloudflare
          <Icon name="external" size={14} />
        </a>{" "}
        for {zone ? <span className="bidi-isolate identifier">{displayText(zone)}</span> : "your domain"} with these
        permissions:
      </p>
      <ul>
        {CLOUDFLARE_TOKEN_PERMISSIONS.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </div>
  );
}

type TokenDialogProps = {
  csrf: string;
  zone: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  /** `trying` when the server tries a renewal with it now. */
  onReplaced: (trying: boolean) => void;
  onCancel: () => void;
};

/** Puts another token in place of the one that keeps the domain and its certificate going. */
export default function TokenDialog({ csrf, zone, returnFocusRef, onReplaced, onCancel }: TokenDialogProps) {
  const id = useId();
  const tokenRef = useRef<HTMLInputElement | null>(null);
  const [token, setToken] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [refused, setRefused] = useState("");
  const [error, setError] = useState("");

  async function send() {
    setSubmitting(true);
    setRefused("");
    setError("");
    try {
      const { status, body } = await setDomainToken(token.trim(), csrf, password);
      if ((status === 200 || status === 202) && body.ok === true) {
        onReplaced(status === 202);
        return;
      }
      const message = errorMessage(body, "The token was not replaced. Try again in a few minutes.");
      if (status === 400 && body.error?.fields?.token !== undefined) {
        setRefused(message);
        tokenRef.current?.focus();
      } else {
        setError(body.error?.code === "reauth_required" ? wrongOwnerPassword : message);
      }
    } catch {
      setError("Redgres did not answer, so it is not known whether the token was replaced. Send it once more.");
    }
    setPassword("");
    setSubmitting(false);
  }

  return (
    <Dialog
      title="Replace the Cloudflare token"
      intro="Redgres asks Cloudflare whether the new token works before the old one goes. Your databases do not notice it."
      confirmLabel="Replace the token"
      incomplete={token.trim() === "" || password === ""}
      submitting={submitting}
      error={error}
      unsaved={token.trim() === "" ? "" : "Cloudflare shows a token only once. The one you entered would be lost."}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void send()}
    >
      <TokenHelp zone={zone} />
      <div className="field-stack">
        <label htmlFor={id}>New API token</label>
        <input
          ref={tokenRef}
          id={id}
          name="cloudflare_api_token"
          type="password"
          autoComplete="off"
          data-autofocus
          value={token}
          maxLength={maxTokenLength}
          readOnly={submitting}
          aria-invalid={refused ? true : undefined}
          aria-describedby={refused ? `${id}-problem` : undefined}
          onChange={(event) => {
            setToken(event.target.value);
            setRefused("");
          }}
        />
        {refused ? (
          <p id={`${id}-problem`} className="field-problem" role="alert">
            {refused}
          </p>
        ) : null}
      </div>
      <PasswordField value={password} submitting={submitting} onChange={setPassword} />
    </Dialog>
  );
}
