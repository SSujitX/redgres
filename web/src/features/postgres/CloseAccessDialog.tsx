import { useState, type RefObject } from "react";
import { errorMessage } from "../../api/client";
import { parsePostgresAccess, setPostgresAccess, type PostgresAccess } from "../../api/postgresAccess";
import Dialog from "../../components/Dialog";
import { notSent, RestartNote } from "./AccessDialog";

type CloseAccessDialogProps = {
  csrf: string;
  state: PostgresAccess;
  returnFocusRef: RefObject<HTMLElement | null>;
  onSent: (state: PostgresAccess) => void;
  onCancel: () => void;
};

/** Closing only makes the server safer, so it takes no password. */
export default function CloseAccessDialog({ csrf, state, returnFocusRef, onSent, onCancel }: CloseAccessDialogProps) {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  async function send() {
    setSubmitting(true);
    setError("");
    try {
      const result = await setPostgresAccess({ open: false }, csrf);
      if (result.status === 202) {
        onSent(parsePostgresAccess(result.body.access) ?? { ...state, applying: true, failed: "" });
        return;
      }
      setError(errorMessage(result.body, notSent));
    } catch {
      setError(notSent);
    }
    setSubmitting(false);
  }

  return (
    <Dialog
      title="Close access from other computers?"
      intro="Applications on other computers lose their databases until you open access again. The connection URLs then work for programs on this server only."
      confirmLabel="Close access"
      submitting={submitting}
      error={error}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void send()}
    >
      <RestartNote pooled={state.pooled_port !== ""} />
    </Dialog>
  );
}
