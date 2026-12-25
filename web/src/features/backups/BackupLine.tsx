import { useEffect, useState } from "react";
import { fetchBackupStatus, type BackupStatus } from "../../api/backup";
import type { SectionId } from "../../nav";
import { countOf } from "../../text/formatCount";
import { duration } from "../server/words";
import { staleAfter } from "./backupText";

/** Why the owner should look at the backups, or empty. */
function problemOf({ configured, last_run: run, last_backup: backup }: BackupStatus): string {
  const ago = Date.now() - Date.parse(backup?.completed_at ?? "");
  if (!configured) {
    return "";
  }
  if (ago > staleAfter) {
    return `No backup for ${duration(ago)}.`;
  }
  const without = backup?.failed_databases?.length ?? 0;
  if (without > 0) {
    return `The last backup has no good copy of ${countOf(without, "database")}.`;
  }
  return run?.outcome === "failed" ? "The last backup did not work." : "";
}

/** One line on Overview, and only when something is wrong. */
export default function BackupLine({ asked, onNavigate }: { asked: number; onNavigate: (id: SectionId) => void }) {
  const [problem, setProblem] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    fetchBackupStatus({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted) {
          setProblem(status === 200 ? problemOf(body) : "");
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [asked]);
  return problem ? (
    <p className="form-warning" role="status">
      {problem}{" "}
      <button type="button" className="link-button" onClick={() => onNavigate("backups")}>
        Backups
      </button>
    </p>
  ) : null;
}
