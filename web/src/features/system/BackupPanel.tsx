import { useEffect, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchBackupStatus, type BackupStatus, type FailedDatabase } from "../../api/backup";
import { IsolatedText, WhenStamp } from "../../components/AuditText";
import LoadProblem from "../../components/LoadProblem";
import { formatBytes } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";
import Missing from "../settings/Missing";

// The timer runs daily, so a healthy server never gets this old.
const staleAfterMs = 36 * 60 * 60 * 1000;
const missing = "it is not known whether the backups work";

function parseTime(value: string | undefined): Date | null {
  const date = new Date(value ?? "");
  return date.getTime() > 0 ? date : null;
}

function Stamp({ value }: { value: Date }) {
  return <WhenStamp value={value.toISOString()} />;
}

type BackupPanelProps = {
  refreshNonce?: number;
  /** The page already says at its top that something did not load, with the button for all of it. */
  toldAbove?: boolean;
};

export default function BackupPanel({ refreshNonce = 0, toldAbove = false }: BackupPanelProps) {
  const [status, setStatus] = useState<BackupStatus | null>(null);
  const [error, setError] = useState("");
  const [reads, setReads] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    fetchBackupStatus({ signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200 && typeof result.body.configured === "boolean") {
          setStatus(result.body);
          return;
        }
        setStatus(null);
        setError(loadMessage(result, missing));
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setStatus(null);
          setError(loadMessage(null, missing));
        }
      });
    return () => controller.abort();
  }, [refreshNonce, reads]);

  return (
    <section className="backup-panel" aria-labelledby="backup-heading">
      <h2 id="backup-heading" tabIndex={-1}>
        Backups
      </h2>
      {error && toldAbove ? <Missing>The backups are not loaded.</Missing> : null}
      {error && !toldAbove ? <LoadProblem text={error} onRetry={() => setReads((count) => count + 1)} /> : null}
      {!status && !error ? (
        <>
          <p className="visually-hidden" role="status">
            Loading backup status.
          </p>
          <dl className="backup-facts" aria-hidden="true">
            {["Last backup", "Last restore test", "Copy on another server"].map((label) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>
                  <span className="loading-line" />
                  <span className="loading-line" />
                </dd>
              </div>
            ))}
          </dl>
        </>
      ) : null}
      {status && !status.configured ? (
        <p className="form-warning">Backups are not set up on this server. Its data cannot be restored after a loss.</p>
      ) : null}
      {status?.configured ? <BackupFacts status={status} /> : null}
    </section>
  );
}

type Judgement = { mark: "good" | "bad" | "unknown"; text: string };

const dayMs = 24 * 60 * 60 * 1000;
const restoreEvidenceMs = 30 * dayMs;

function judgeRestore(outcome: string | undefined, at: Date | null): Judgement {
  if (!at) {
    return { mark: "unknown", text: "Not run yet" };
  }
  if (outcome === "succeeded") {
    return { mark: Date.now() - at.getTime() > restoreEvidenceMs ? "unknown" : "good", text: "Passed" };
  }
  return outcome === "failed" ? { mark: "bad", text: "Failed" } : { mark: "unknown", text: "Result not reported" };
}

const failureReasons: Record<string, string> = {
  no_connections: "It accepts no connections.",
  interrupted_drop: "Dropping it was interrupted.",
  dump_failed: "Its dump failed.",
  restore_failed: "Its dump did not pass the restore test.",
};

function FailedDatabases({ databases }: { databases: FailedDatabase[] }) {
  return (
    <>
      <p>{databases.length === 1 ? "This database has" : "These databases have"} no good backup in the last run:</p>
      <ul className="backup-missing">
        {databases.map((database) => {
          const goodAt = parseTime(database.last_good_at ?? undefined);
          return (
            <li key={database.name}>
              <IsolatedText value={database.name} identifier />
              <span className="backup-detail">
                {failureReasons[database.reason ?? ""] ?? "Its backup failed."}{" "}
                {goodAt ? (
                  <>
                    Last good backup: <Stamp value={goodAt} />
                  </>
                ) : (
                  "This server keeps no good backup of it."
                )}
              </span>
            </li>
          );
        })}
      </ul>
    </>
  );
}

function BackupFacts({ status }: { status: BackupStatus }) {
  const backup = status.last_backup;
  const backupAt = parseTime(backup?.completed_at);
  const testAt = parseTime(status.last_restore_test?.completed_at);
  const restore = judgeRestore(status.last_restore_test?.outcome, testAt);
  const failed = backup?.failed_databases ?? [];
  const notRestored = failed.filter((database) => database.reason === "restore_failed").length;
  if (restore.mark === "bad" && notRestored > 0) {
    restore.text = `Failed for ${countOf(notRestored, "database")}`;
  }
  const copiedAt = parseTime(status.off_host?.copied_at);
  const copied = status.off_host?.completed === true && copiedAt !== null;
  const copyOutdated = copied && backupAt !== null && backupAt.getTime() - copiedAt.getTime() > dayMs;
  const stale = backupAt !== null && Date.now() - backupAt.getTime() > staleAfterMs;
  const databases = backup?.database_count;
  const runFailed = status.last_run?.outcome === "failed";

  // The most serious problem first; one message is enough to act on.
  const problem =
    runFailed || failed.length > 0
      ? "The last backup run failed."
      : restore.mark === "bad"
        ? "The last restore test failed, so this backup may not be usable."
        : stale
          ? "There is no backup from the last 36 hours."
          : testAt && restore.mark === "unknown"
            ? "No restore test has passed in the last 30 days."
            : "";

  return (
    <>
      {problem ? (
        <div className="form-warning" role="alert">
          <p>
            {problem} See why on the server with <code>journalctl -u redgres-backup.service</code>.
          </p>
          {failed.length > 0 ? <FailedDatabases databases={failed} /> : null}
        </div>
      ) : null}
      <dl className="backup-facts">
        <div className={`backup-${runFailed ? "bad" : backupAt && !stale ? "good" : "unknown"}`}>
          <dt>Last backup</dt>
          <dd>
            {backupAt ? <Stamp value={backupAt} /> : "None yet"}
            {backupAt && (typeof databases === "number" || typeof backup?.size_bytes === "number") ? (
              <span className="backup-detail">
                {[
                  typeof databases === "number" ? `${databases} ${databases === 1 ? "database" : "databases"}` : "",
                  typeof backup?.size_bytes === "number" ? formatBytes(backup.size_bytes) : "",
                ]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            ) : null}
            {runFailed ? <span className="backup-detail">The last run failed</span> : null}
          </dd>
        </div>
        <div className={`backup-${restore.mark}`}>
          <dt>Last restore test</dt>
          <dd>
            {restore.text}
            {testAt ? (
              <span className="backup-detail">
                <Stamp value={testAt} />
              </span>
            ) : null}
          </dd>
        </div>
        <div className={`backup-${copied && !copyOutdated ? "good" : "unknown"}`}>
          <dt>Copy on another server</dt>
          <dd>
            {copied ? (copyOutdated ? "Older than the last backup" : "Copied") : status.off_host?.configured ? "Not copied" : "Not set up"}
            <span className="backup-detail">
              {copied ? <Stamp value={copiedAt} /> : "Losing this server also loses its backups."}
            </span>
          </dd>
        </div>
      </dl>
    </>
  );
}
