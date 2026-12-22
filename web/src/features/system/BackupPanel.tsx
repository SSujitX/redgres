import { useEffect, useState } from "react";
import { fetchBackupStatus, type BackupStatus } from "../../api/backup";
import { formatBytes } from "../../text/formatBytes";

// The timer runs daily, so a healthy server never gets this old.
const staleAfterMs = 36 * 60 * 60 * 1000;
const unavailable = "Backup status is unavailable. Try again.";

function parseTime(value: string | undefined): Date | null {
  const date = new Date(value ?? "");
  return date.getTime() > 0 ? date : null;
}

function Stamp({ value }: { value: Date }) {
  const iso = value.toISOString();
  return <time dateTime={iso}>{`${iso.slice(0, 16).replace("T", " ")} UTC`}</time>;
}

export default function BackupPanel({ refreshNonce = 0 }: { refreshNonce?: number }) {
  const [status, setStatus] = useState<BackupStatus | null>(null);
  const [error, setError] = useState("");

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
        setError(unavailable);
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setStatus(null);
          setError(unavailable);
        }
      });
    return () => controller.abort();
  }, [refreshNonce]);

  return (
    <section className="panel backup-panel" aria-labelledby="backup-heading">
      <h2 id="backup-heading">Backups</h2>
      {error ? (
        <p className="form-warning" role="alert">
          {error}
        </p>
      ) : null}
      {!status && !error ? (
        <p className="muted-copy" role="status">
          Loading backup status.
        </p>
      ) : null}
      {status && !status.configured ? (
        <p className="form-warning">Backups are not set up on this server. Its data cannot be restored after a loss.</p>
      ) : null}
      {status?.configured ? <BackupFacts status={status} /> : null}
    </section>
  );
}

function BackupFacts({ status }: { status: BackupStatus }) {
  const backup = status.last_backup;
  const backupAt = parseTime(backup?.completed_at);
  const testAt = parseTime(status.last_restore_test?.completed_at);
  const testPassed = status.last_restore_test?.outcome === "succeeded";
  const copiedAt = parseTime(status.off_host?.copied_at);
  const runFailed = status.last_run?.outcome === "failed";
  const stale = backupAt !== null && Date.now() - backupAt.getTime() > staleAfterMs;
  const databases = backup?.database_count;

  return (
    <>
      {runFailed || stale ? (
        <p className="form-warning" role="alert">
          {runFailed ? "The last backup run failed." : "There is no backup from the last day."} Check it on the server with{" "}
          <code>journalctl -u redgres-backup.service</code>.
        </p>
      ) : null}
      <dl className="fact-list">
        <div>
          <dt>Last backup</dt>
          <dd>
            {backupAt ? (
              <>
                <Stamp value={backupAt} />
                {typeof databases === "number" ? `, ${databases} ${databases === 1 ? "database" : "databases"}` : ""}
                {typeof backup?.size_bytes === "number" ? `, ${formatBytes(backup.size_bytes)}` : ""}
              </>
            ) : (
              "None yet"
            )}
          </dd>
        </div>
        <div>
          <dt>Last restore test</dt>
          <dd>
            {testAt ? (
              <>
                {testPassed ? "Passed" : "Failed"}, <Stamp value={testAt} />
              </>
            ) : (
              "Not run yet"
            )}
          </dd>
        </div>
        <div>
          <dt>Copy on another server</dt>
          <dd>
            {status.off_host?.completed && copiedAt ? (
              <>
                Copied, <Stamp value={copiedAt} />
              </>
            ) : status.off_host?.configured ? (
              "Not copied"
            ) : (
              "Not set up. Losing this server also loses its backups."
            )}
          </dd>
        </div>
      </dl>
    </>
  );
}
