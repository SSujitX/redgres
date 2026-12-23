import { useState, type ReactNode, type RefObject } from "react";
import { errorMessage, startCare, type CareRequest } from "../../api/server";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import PasswordField from "../../components/PasswordField";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";

/** What is asked before an action: what happens, what goes down, and the button named after it. */
export type CareQuestion = {
  title: string;
  intro: ReactNode;
  confirm: string;
  request: CareRequest;
  children?: ReactNode;
  /** What was chosen so far cannot be sent. */
  incomplete?: boolean;
};

type CareDialogProps = {
  csrf: string;
  question: CareQuestion;
  returnFocusRef: RefObject<HTMLElement | null>;
  onStarted: (id: string, request: CareRequest) => void;
  /** The server does something else already, or knows more than this page. */
  onOutdated: () => void;
  onCancel: () => void;
};

const notStarted = "The server did not take the request. Nothing was changed. Try again.";

export default function CareDialog({ csrf, question, returnFocusRef, onStarted, onOutdated, onCancel }: CareDialogProps) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  /** Sending the same again cannot work. */
  const [outdated, setOutdated] = useState(false);
  const lockout = useLockout(() => setError(""));

  async function send() {
    setSubmitting(true);
    setError("");
    lockout.clear();
    try {
      const result = await startCare(question.request, password, csrf);
      if (result.status === 202 && typeof result.body.id === "string") {
        onStarted(result.body.id, question.request);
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
        setOutdated(true);
        setError("The server is at work already. Close this and wait until it is done.");
        onOutdated();
      } else if (code === "conflict") {
        setOutdated(true);
        setError("Something changed since you opened this page. Close this and look at the new list.");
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
      title={question.title}
      intro={question.intro}
      confirmLabel={question.confirm}
      incomplete={lockout.locked || outdated || password === "" || question.incomplete}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void send()}
    >
      {question.children}
      <PasswordField first value={password} submitting={submitting} onChange={setPassword} />
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}
