import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { errorMessage, startCare, type CareRequest } from "../../api/server";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import PasswordField from "../../components/PasswordField";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import { Said } from "../backups/BackupParts";
import type { Phrase } from "../backups/backupText";

/** What is asked before an action: what happens, what goes down, and the button named after it. */
export type CareQuestion = {
  /** With the name of a database apart, which can be longer than the window is wide. */
  title: Phrase;
  intro: ReactNode;
  confirm: string;
  /** Null when there is nothing to ask for. The window then only says why. A look takes no password. */
  request: CareRequest | null;
  /** What the button does when there is no request: ask the server once more. */
  onAgain?: () => void;
  children?: ReactNode;
  /** What was chosen so far cannot be sent. */
  incomplete?: boolean;
  /** A box to check before the button works, for what has to be read first. */
  agree?: string;
};

type CareDialogProps = {
  csrf: string;
  question: CareQuestion;
  /** The question shows what the server says now, so after a change it can be answered again in place. */
  follows?: boolean;
  returnFocusRef: RefObject<HTMLElement | null>;
  onStarted: (id: string, request: CareRequest) => void;
  /** The server does something else already, or knows more than this page. */
  onOutdated: () => void;
  onCancel: () => void;
};

const notStarted = "The server did not take the request. Nothing was changed.";

export default function CareDialog({ csrf, question, follows = false, returnFocusRef, onStarted, onOutdated, onCancel }: CareDialogProps) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [agreed, setAgreed] = useState(false);
  /** Sending the same again cannot work. */
  const [outdated, setOutdated] = useState(false);
  const lockout = useLockout(() => setError(""));
  const { request } = question;
  const insideRef = useRef<HTMLParagraphElement>(null);
  const asksPassword = request !== null && request.action !== "check";

  // What went wrong belongs to the question that was asked.
  useEffect(() => {
    setError("");
    setPassword("");
    // The field or button that had the focus may be gone with it.
    if (document.activeElement === document.body) {
      insideRef.current?.closest<HTMLElement>('[role="dialog"]')?.focus();
    }
  }, [request?.action]);

  async function send() {
    if (!request) {
      question.onAgain?.();
      return;
    }
    setSubmitting(true);
    setError("");
    lockout.clear();
    try {
      const result = await startCare(request, password, csrf);
      if (result.status === 202 && typeof result.body.id === "string") {
        onStarted(result.body.id, request);
        setSubmitting(false);
        return;
      }
      const code = result.body.error?.code;
      setPassword("");
      if (code === "reauth_required") {
        setError(wrongOwnerPassword);
      } else if (result.status === 429) {
        lockout.start(result.retryAfter);
        setError(errorMessage(result.body, "Too many wrong passwords. Try again later."));
      } else if (code === "operation_in_progress") {
        setOutdated(!follows);
        setError(follows ? "The server is at work already." : "The server is at work already. Close this and wait until it is done.");
        onOutdated();
      } else if (code === "conflict") {
        setOutdated(!follows);
        setError(
          follows
            ? "Something changed on the server. Look at the sizes again and confirm once more."
            : "Something changed since you opened this page. Close this and look at the new list.",
        );
        onOutdated();
      } else {
        setError(errorMessage(result.body, notStarted));
      }
    } catch {
      setPassword("");
      setError(notStarted);
    }
    setSubmitting(false);
  }

  return (
    <Dialog
      title={<Said text={question.title} />}
      intro={question.intro}
      confirmLabel={request || question.onAgain ? question.confirm : undefined}
      cancelLabel={asksPassword ? "Cancel" : "Close"}
      incomplete={outdated || question.incomplete || (question.agree !== undefined && !agreed) || (asksPassword && (lockout.locked || password === ""))}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void send()}
    >
      {question.children}
      {question.agree ? (
        <label className="care-agree">
          <input
            type="checkbox"
            data-autofocus
            checked={agreed}
            aria-disabled={submitting || undefined}
            onChange={(event) => submitting || setAgreed(event.target.checked)}
          />
          {question.agree}
        </label>
      ) : null}
      {asksPassword ? <PasswordField first={!question.agree} value={password} submitting={submitting} onChange={setPassword} /> : null}
      <p ref={insideRef} className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}
