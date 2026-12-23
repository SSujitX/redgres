import { useId, useRef, useState, type ReactNode } from "react";
import { errorMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import { setAuditDays, setLogLimit } from "../../api/storage";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import LoadProblem from "../../components/LoadProblem";
import PasswordField from "../../components/PasswordField";
import { formatDay } from "../../text/auditText";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { formatLimit, formatSize } from "../../text/formatBytes";
import { countOf, formatCount } from "../../text/formatCount";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import type { StorageAnswer } from "../system/useStorage";
import SettingRow from "./SettingRow";

const notSaved = "This setting could not be saved. Try again.";

const longSpans: Record<number, string> = { 180: "6 months", 365: "1 year" };

function daysText(days: number): string {
  return longSpans[days] ?? `${days} days`;
}

/** How much of the server logs and of the audit log stays, beside what is there now. */
export default function RecordLimits({ csrf, answer }: { csrf: string; answer: StorageAnswer }) {
  const { storage, error, readAgain, saved } = answer;
  // Without any answer the page says so. This is about counting again, after a change.
  return (
    <>
      {error ? <LoadProblem text={error} onRetry={readAgain} /> : null}
      {storage ? (
        <>
          <ul className="setting-rows">
            <KeepRow
              name="Server logs"
              value={storage.logs.limit_mb}
              choices={storage.logs.choices_mb}
              label={(mb) => `Keep at most ${formatLimit(mb)}`}
              question={(mb) => ({
                title: `Keep at most ${formatLimit(mb)} of server logs?`,
                intro: `The oldest lines of the system, PostgreSQL and PgBouncer are deleted until the rest fits into ${formatLimit(mb)}.`,
                confirm: "Delete old logs",
              })}
              save={(mb, password) => setLogLimit(mb, password, csrf)}
              onSaved={(mb) => saved({ limit_mb: mb })}
            >
              {storage.logs.used
                ? `System ${formatSize(storage.logs.used.system_bytes)}, PostgreSQL with PgBouncer ${formatSize(
                    storage.logs.used.database_bytes,
                  )}.`
                : "The size cannot be read right now."}{" "}
              Checked every hour, the oldest go first.
            </KeepRow>
            <KeepRow
              name="Audit log"
              value={storage.audit.keep_days}
              choices={storage.audit.choices_days}
              label={(days) => `Keep for ${daysText(days)}`}
              question={(days) => ({
                title: `Keep the audit log for ${daysText(days)}?`,
                intro: `Entries older than ${daysText(days)} are deleted.`,
                confirm: "Delete old entries",
              })}
              save={(days, password) => setAuditDays(days, password, csrf)}
              onSaved={(days) => saved({ keep_days: days })}
            >
              {storage.audit.events > 0
                ? `${countOf(storage.audit.events, "entry", "entries")}${
                    storage.audit.oldest_at ? ` since ${formatDay(storage.audit.oldest_at)}` : ""
                  }.`
                : "No entries yet."}{" "}
              Never more than {formatCount(storage.audit.max_events)}.
            </KeepRow>
          </ul>
          <p className="settings-note muted-copy">
            The logs of Redis, pgAdmin and Redis Insight have a limit of their own: 30 MB each.
          </p>
        </>
      ) : error ? null : (
        <>
          <p className="visually-hidden" role="status">
            Loading how much is kept.
          </p>
          <ul className="setting-rows" aria-hidden="true">
            {["Server logs", "Audit log"].map((name, index) => (
              <li key={name}>
                <SettingRow id={`loading-${index}`} name={name} about={<span className="loading-line" />} wide>
                  <span className="loading-line" />
                </SettingRow>
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}

type Question = { title: string; intro: string; confirm: string };

type KeepRowProps = {
  name: string;
  value: number;
  choices: number[];
  label: (value: number) => string;
  /** What is asked before a lower value, because that deletes something. */
  question: (value: number) => Question;
  save: (value: number, password: string) => Promise<ApiResult<ApiErrorBody>>;
  onSaved: (value: number) => void;
  children: ReactNode;
};

/** What is there now, and how much of it stays. More is saved at once, less asks for the password. */
function KeepRow({ name, value, choices, label, question, save, onSaved, children }: KeepRowProps) {
  const [saving, setSaving] = useState<number | null>(null);
  const [asking, setAsking] = useState<number | null>(null);
  const [error, setError] = useState("");
  const selectRef = useRef<HTMLSelectElement | null>(null);
  const id = useId();

  async function choose(next: number) {
    // While one choice is on its way the next one waits for the owner, not in a queue.
    if (saving !== null || next === value) {
      return;
    }
    setError("");
    if (next < value) {
      setAsking(next);
      return;
    }
    setSaving(next);
    try {
      const result = await save(next, "");
      if (result.status === 200) {
        onSaved(next);
      } else if (result.body.error?.code === "reauth_required") {
        // Another tab has chosen more in the meantime, so this deletes something after all.
        setAsking(next);
      } else {
        setError(errorMessage(result.body, notSaved));
      }
    } catch {
      setError(notSaved);
    }
    setSaving(null);
  }

  return (
    <li>
      <SettingRow id={id} name={name} about={children} problem={error} wide>
        <select
          ref={selectRef}
          aria-labelledby={`${id}-name`}
          aria-describedby={error ? `${id}-about ${id}-problem` : `${id}-about`}
          aria-disabled={saving !== null || undefined}
          value={asking ?? saving ?? value}
          onChange={(event) => void choose(Number(event.target.value))}
        >
          {choices.map((choice) => (
            <option key={choice} value={choice}>
              {label(choice)}
            </option>
          ))}
        </select>
      </SettingRow>
      {asking === null ? null : (
        <LessDialog
          question={question(asking)}
          save={(password) => save(asking, password)}
          returnFocusRef={selectRef}
          onCancel={() => setAsking(null)}
          onSaved={() => {
            setAsking(null);
            onSaved(asking);
          }}
        />
      )}
    </li>
  );
}

function LessDialog({
  question,
  save,
  returnFocusRef,
  onCancel,
  onSaved,
}: {
  question: Question;
  save: (password: string) => Promise<ApiResult<ApiErrorBody>>;
  returnFocusRef: React.RefObject<HTMLSelectElement | null>;
  onCancel: () => void;
  onSaved: () => void;
}) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const lockout = useLockout(() => setError(""));

  async function confirm() {
    setSubmitting(true);
    setError("");
    lockout.clear();
    try {
      const result = await save(password);
      if (result.status === 200) {
        onSaved();
        return;
      }
      setPassword("");
      if (result.body.error?.code === "reauth_required") {
        setError(wrongOwnerPassword);
      } else if (result.status === 429) {
        lockout.start(result.retryAfter);
        setError(errorMessage(result.body, "Too many wrong passwords. Try again later."));
      } else {
        setError(errorMessage(result.body, notSaved));
      }
    } catch {
      setError(notSaved);
    }
    setSubmitting(false);
  }

  return (
    <Dialog
      title={question.title}
      intro={`${question.intro} ${cannotBeUndone}`}
      confirmLabel={question.confirm}
      danger
      incomplete={lockout.locked || password === ""}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void confirm()}
    >
      <PasswordField value={password} submitting={submitting} onChange={setPassword} />
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}
