import { useState, type ReactNode, type RefObject } from "react";
import { errorMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import PasswordField from "../../components/PasswordField";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import { restoreReason } from "./backupText";

type BackupDialogProps<T> = {
  title: string;
  intro?: ReactNode;
  confirm: string;
  danger?: boolean;
  /** What was entered so far cannot be sent. */
  incomplete?: boolean;
  /** Why it cannot be done at all. It stands in place of the password, which nobody types for nothing. */
  refusal?: ReactNode;
  /** The password is the first field, so the focus starts there. */
  passwordFirst?: boolean;
  /** What is entered must not change while it is sent. */
  children?: ReactNode | ((submitting: boolean) => ReactNode);
  returnFocusRef: RefObject<HTMLElement | null>;
  send: (ownerPassword: string) => Promise<ApiResult<T & ApiErrorBody>>;
  /** The server took it. */
  onDone: (body: T) => void;
  /** The server knows more than this page. */
  onOutdated: () => void;
  /** What only this dialog can say to a refusal, or empty. */
  explain?: (problem: NonNullable<ApiErrorBody["error"]>) => string;
  /** What closing would lose, as a sentence. */
  unsaved?: string;
  /** Says at its field what is wrong with what was entered, and answers whether it could. The password then stays. */
  onFields?: (fields: Record<string, string>) => boolean;
  onCancel: () => void;
};

const notTaken = "The server did not take the request. Nothing was changed.";

/** What every dialog of this page has in common: the owner password at the end, and what the server may say to it. */
export default function BackupDialog<T>({
  title,
  intro,
  confirm,
  danger,
  incomplete = false,
  refusal,
  passwordFirst = false,
  children,
  returnFocusRef,
  send,
  onDone,
  onOutdated,
  explain,
  unsaved,
  onFields,
  onCancel,
}: BackupDialogProps<T>) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const lockout = useLockout(() => setError(""));

  async function confirmed() {
    setSubmitting(true);
    setError("");
    lockout.clear();
    const result = await send(password).catch(() => null);
    setSubmitting(false);
    if (result?.body.error?.fields && onFields?.(result.body.error.fields)) {
      return;
    }
    setPassword("");
    if (result && result.status >= 200 && result.status < 300) {
      onDone(result.body);
      return;
    }
    const problem = result?.body.error;
    const own = problem ? explain?.(problem) : "";
    if (own) {
      setError(own);
    } else if (problem?.code === "reauth_required") {
      setError(wrongOwnerPassword);
    } else if (result?.status === 429) {
      lockout.start(result.retryAfter);
      setError(errorMessage(result.body, "Too many wrong passwords. Try again later."));
    } else if (problem?.code === "operation_in_progress") {
      setError("The server is at work already. Wait until it is done.");
      onOutdated();
    } else if (problem?.code === "conflict") {
      setError(conflict(problem.fields ?? {}));
      onOutdated();
    } else {
      setError(errorMessage(result?.body ?? {}, notTaken));
    }
  }

  return (
    <Dialog
      title={title}
      intro={intro}
      confirmLabel={refusal ? undefined : confirm}
      cancelLabel={refusal ? "Close" : "Cancel"}
      danger={danger}
      incomplete={incomplete || lockout.locked || password === ""}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      unsaved={unsaved}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void confirmed()}
    >
      {typeof children === "function" ? children(submitting) : children}
      {refusal ?? <PasswordField first={passwordFirst} value={password} submitting={submitting} onChange={setPassword} />}
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}

/** Why the server said no to something that this page still offered. */
function conflict({ reason = "", ...fields }: Record<string, string>): string {
  switch (reason) {
    case "":
    case "changed":
      return "Something changed since you opened this. Close it and look at the list again.";
    case "newest_good":
      return "This is the newest backup that passed its test, so it stays.";
    default:
      return restoreReason(reason, {
        detail: fields.detail,
        need_bytes: Number(fields.need_bytes) || 0,
        free_bytes: Number(fields.free_bytes) || 0,
      }).text;
  }
}
