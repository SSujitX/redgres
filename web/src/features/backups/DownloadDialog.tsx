import { useState, type RefObject } from "react";
import { askForFile, type Backup, type DownloadTicket } from "../../api/backups";
import { isPrivateConnection } from "../../connection";
import { countOf } from "../../text/formatCount";
import { listOf, plainSize } from "../server/words";
import BackupDialog from "./BackupDialog";
import { Names, NotEncrypted, Said, type Go } from "./BackupParts";
import { leftOutOf, momentIn, notRestored, type Phrase } from "./backupText";
import FilePassword, { isFilePassword } from "./FilePassword";

type DownloadDialogProps = {
  backup: Backup;
  /** This browser takes one away right now. */
  running: boolean;
  csrf: string;
  go: Go;
  returnFocusRef: RefObject<HTMLElement | null>;
  onReady: (ticket: DownloadTicket) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

/** What the restore test says against this file. Empty when it passed. */
function doubt(backup: Backup): Phrase {
  const bad = notRestored(backup);
  if (bad.length > 0) {
    return ["The restore test failed for ", bad, `. This file may not bring ${bad.length === 1 ? "it" : "them"} back.`];
  }
  switch (backup.test) {
    case "failed":
      return "This backup did not pass its restore test, so the file may not bring everything back.";
    case "running":
      return "Its restore test has not ended yet.";
    case "not_tested":
      return "Nobody has tested whether it can be restored.";
    default:
      return "";
  }
}

/** What the file has and has not, and the password that locks it. */
export default function DownloadDialog({ backup, running, csrf, go, onReady, ...rest }: DownloadDialogProps) {
  const [password, setPassword] = useState("");
  const open = isPrivateConnection();
  const { databases, redis, outside } = backup;
  const holds = [
    databases.length > 0 ? `${countOf(databases.length, "database")} with their users and passwords` : "",
    redis ? "Redis" : "",
    "the records of Redgres",
  ].filter(Boolean);
  const lacking = leftOutOf(backup).map(({ name }) => name);
  const doubted = doubt(backup);
  const foreign = outside.filter(({ kind }) => kind === "database").map(({ name }) => name);
  return (
    <BackupDialog<DownloadTicket>
      {...rest}
      title="Download this backup?"
      intro={
        <>
          One file for a new server: {listOf(holds)}. It is from {momentIn(backup.made_at)}, and{" "}
          {plainSize(backup.file_bytes ?? backup.size_bytes)} large.
        </>
      }
      confirm="Download"
      incomplete={!isFilePassword(password)}
      refusal={open ? undefined : <NotEncrypted go={go} />}
      send={(ownerPassword) => askForFile(backup.id, password, ownerPassword, csrf)}
      onDone={onReady}
    >
      {(submitting) => (
        <>
          {doubted ? (
            <p className="form-warning">
              <Said text={doubted} />
            </p>
          ) : null}
          <p>
            Not in it:{" "}
            {lacking.length > 0 ? (
              <>
                <Names values={lacking} /> (could not be saved),{" "}
              </>
            ) : null}
            {foreign.length > 0 ? (
              <>
                <Names values={foreign} /> (made outside Redgres),{" "}
              </>
            ) : null}
            the domain, and files that your applications keep on this server.
          </p>
          {open ? (
            <>
              {running ? <p className="field-hint">The download that runs now ends when this one begins.</p> : null}
              <FilePassword fresh first value={password} submitting={submitting} onChange={setPassword} />
            </>
          ) : null}
        </>
      )}
    </BackupDialog>
  );
}
