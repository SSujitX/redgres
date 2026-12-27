import { useEffect, useState } from "react";
import { fetchBackupStatus, type BackupStatus } from "../../api/backup";
import type { SectionId } from "../../nav";
import { countOf } from "../../text/formatCount";
import { duration, listOf } from "../server/words";
import { BroughtIn } from "./BackupParts";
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
  const parts = [
    ...(backup?.without ?? []).map(({ part }) => part),
    ...(backup?.untested ?? []).filter(({ part, reason }) => part === "redis" && reason === "restore_failed").map(({ part }) => part),
  ];
  if (parts.length > 0) {
    const names = [parts.includes("redis") ? "Redis" : "", parts.includes("records") ? "the records of Redgres" : ""];
    return `The last backup has no good copy of ${listOf(names.filter(Boolean))}.`;
  }
  if (run?.outcome === "failed") {
    return "The last backup did not work.";
  }
  if (backup?.untested?.some(({ reason }) => reason === "no_room")) {
    return "The last backup was not tested, because there was not enough room for the test.";
  }
  return copyLate ? "No copy of a backup has left this server for a week or more. If the server is lost, so are they all." : "";
}

type BackupLineProps = { asked: number; onNavigate: (id: SectionId) => void; onSelectArticle: (id: string, place?: string) => void };

/** One line on Overview, and only when something is wrong. */
export default function BackupLine({ asked, onNavigate, onSelectArticle }: BackupLineProps) {
  const [{ problem, outside }, setSeen] = useState({ problem: lastSeen.problem, outside: lastSeen.outside });
  useEffect(() => {
    const controller = new AbortController();
    fetchBackupStatus({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted) {
          lastSeen.problem = status === 200 ? problemOf(body) : "";
          lastSeen.outside = status === 200 ? (body.outside ?? []) : [];
          setSeen({ problem: lastSeen.problem, outside: lastSeen.outside });
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [asked]);
  if (!problem && outside.length > 0) {
    return (
      <p className="form-warning" role="status">
        <BroughtIn names={outside} lacking="The file of a backup is" go={{ onSelectArticle }} />
      </p>
    );
  }
  return problem ? (
    <p className="form-warning" role="status">
      {problem}{" "}
      <button type="button" className="link-button" onClick={() => onNavigate("backups")}>
        Backup and restore
      </button>
    </p>
  ) : null;
}
