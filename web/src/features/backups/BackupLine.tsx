import { useEffect, useState } from "react";
import { fetchBackupStatus, type BackupStatus } from "../../api/backup";
import type { SectionId } from "../../nav";
import { countOf } from "../../text/formatCount";
import { duration } from "../server/words";
import { lastSeen } from "./lastSeen";

/** Why the owner should look at the backups, or empty. */
function problemOf({ configured, overdue, last_run: run, last_backup: backup, copy_late: copyLate }: BackupStatus): string {
  if (!configured) {
    return "";
  }
  if (overdue) {
    return backup?.completed_at ? `No backup for ${duration(Date.now() - Date.parse(backup.completed_at))}.` : "There is no backup yet.";
  }
  const without = backup?.failed_databases?.length ?? 0;
  if (without > 0) {
    return `The last backup has no good copy of ${countOf(without, "database")}.`;
  }
  if (run?.outcome === "failed") {
    return "The last backup did not work.";
  }
  return copyLate ? "No copy of a backup has left this server for a week or more. If the server is lost, so are they all." : "";
}

/** One line on Overview, and only when something is wrong. */
export default function BackupLine({ asked, onNavigate }: { asked: number; onNavigate: (id: SectionId) => void }) {
  const [problem, setProblem] = useState(lastSeen.problem);
  useEffect(() => {
    const controller = new AbortController();
    fetchBackupStatus({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted) {
          lastSeen.problem = status === 200 ? problemOf(body) : "";
          setProblem(lastSeen.problem);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [asked]);
  return problem ? (
    <p className="form-warning" role="status">
      {problem}{" "}
      <button type="button" className="link-button" onClick={() => onNavigate("backups")}>
        Backup and restore
      </button>
    </p>
  ) : null;
}
