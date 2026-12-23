import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { errorMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import { fetchStorage, setAuditDays, setLogLimit, type Storage } from "../../api/storage";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import PasswordField from "../../components/PasswordField";
import { formatDay } from "../../text/auditText";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { formatBytes } from "../../text/formatBytes";
import { countOf, formatCount } from "../../text/formatCount";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import { headingPlace } from "../docs/places";

const unavailable = "These sizes could not be loaded. Try again.";
const notSaved = "This setting could not be saved. Try again.";
const lowShare = 0.1;

/** The choices are named in MB and GB, so what they are compared with is as well. A number stays with its unit. */
function sizeText(bytes: number): string {
  return formatBytes(bytes).replace(".0 ", " ").replace("iB", "B").replace(" ", "\u00a0");
}

function limitText(mb: number): string {
  return sizeText(mb * 1024 * 1024);
}

const longSpans: Record<number, string> = { 180: "6 months", 365: "1 year" };

function daysText(days: number): string {
  return longSpans[days] ?? `${days} days`;
}

export default function StoragePanel({
  csrf,
  refreshNonce = 0,
  onSelectArticle,
}: {
  csrf: string;
  refreshNonce?: number;
  onSelectArticle?: (id: string, place?: string) => void;
}) {
  const [storage, setStorage] = useState<Storage | null>(null);
  const [error, setError] = useState("");
  const [reads, setReads] = useState(0);
  const sectionRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    fetchStorage({ signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        const { disk = null, logs, audit } = result.body;
        if (result.status === 200 && logs && audit) {
          setStorage({ disk, logs, audit });
          setError("");
        } else {
          setError(errorMessage(result.body, unavailable));
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setError(unavailable);
        }
      });
    return () => controller.abort();
  }, [refreshNonce, reads]);

  const readAgain = () => setReads((count) => count + 1);
  const disk = storage?.disk && storage.disk.total_bytes > 0 ? storage.disk : null;
  const freeShare = disk ? disk.free_bytes / disk.total_bytes : 1;

  return (
    <section ref={sectionRef} className="storage-panel" aria-labelledby="storage-heading" tabIndex={-1}>
      <h2 id="storage-heading">Disk space</h2>
      {error ? (
        <div className="storage-problem">
          <p className="form-warning" role="alert">
            {error}
          </p>
          <button
            type="button"
            className="text-button"
            onClick={() => {
              // The button goes away with the message.
              sectionRef.current?.focus({ preventScroll: true });
              setError("");
              readAgain();
            }}
          >
            Try again
          </button>
        </div>
      ) : null}
      {freeShare < lowShare ? (
        <p className="form-warning" role="alert">
          {freeShare < 0.01 ? "Less than 1%" : `Only ${Math.floor(freeShare * 100)}%`} of the disk is free. PostgreSQL stops
          when the disk is full.{" "}
          <button type="button" className="link-button" onClick={() => onSelectArticle?.("disk-space", headingPlace("If the disk is full"))}>
            What to do
          </button>
        </p>
      ) : null}
      {storage ? (
        <>
          <ul className="storage-rows">
            {disk ? (
              <li>
                <div>
                  <h3>Disk</h3>
                  <p className="muted-copy metric">
                    {sizeText(disk.free_bytes)} free of {sizeText(disk.total_bytes)}
                  </p>
                </div>
                <div className={freeShare < lowShare ? "storage-bar storage-bar-low" : "storage-bar"} aria-hidden="true">
                  <span style={{ width: `${(1 - freeShare) * 100}%` }} />
                </div>
              </li>
            ) : null}
            <KeepRow
              name="Server logs"
              value={storage.logs.limit_mb}
              choices={storage.logs.choices_mb}
              label={(mb) => `Keep at most ${limitText(mb)}`}
              question={(mb) => ({
                title: `Keep at most ${limitText(mb)} of server logs?`,
                intro: `The oldest lines of the system, PostgreSQL and PgBouncer are deleted until the rest fits into ${limitText(mb)}.`,
                confirm: "Delete old logs",
              })}
              save={(mb, password) => setLogLimit(mb, password, csrf)}
              onSaved={(mb) => {
                setStorage((now) => now && { ...now, logs: { ...now.logs, limit_mb: mb } });
                readAgain();
              }}
            >
              {storage.logs.used
                ? `System ${sizeText(storage.logs.used.system_bytes)}, PostgreSQL with PgBouncer ${sizeText(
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
              onSaved={(days) => {
                setStorage((now) => now && { ...now, audit: { ...now.audit, keep_days: days } });
                readAgain();
              }}
            >
              {storage.audit.events > 0
                ? `${countOf(storage.audit.events, "entry", "entries")}${
                    storage.audit.oldest_at ? ` since ${formatDay(storage.audit.oldest_at)}` : ""
                  }.`
                : "No entries yet."}{" "}
              Never more than {formatCount(storage.audit.max_events)}.
            </KeepRow>
          </ul>
          <p className="storage-note muted-copy">
            The logs of Redis, pgAdmin and Redis Insight have a limit of their own: 30 MB each.
          </p>
        </>
      ) : error ? null : (
        <>
          <p className="visually-hidden" role="status">
            Loading disk space.
          </p>
          <ul className="storage-rows" aria-hidden="true">
            {["Disk", "Server logs", "Audit log"].map((name) => (
              <li key={name}>
                <div>
                  <h3>{name}</h3>
                  <span className="loading-line" />
                </div>
                <span className="loading-line" />
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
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
      <div>
        <h3 id={`${id}-name`}>{name}</h3>
        <p id={`${id}-about`} className="muted-copy metric">
          {children}
        </p>
        {error ? (
          <p id={`${id}-error`} className="field-problem" role="alert">
            {error}
          </p>
        ) : null}
      </div>
      <select
        ref={selectRef}
        aria-labelledby={`${id}-name`}
        aria-describedby={error ? `${id}-about ${id}-error` : `${id}-about`}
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
