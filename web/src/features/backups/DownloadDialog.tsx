import { useState, type RefObject } from "react";
import { askForFile, type Backup, type DownloadTicket } from "../../api/backups";
import { isPrivateConnection } from "../../connection";
import { countOf } from "../../text/formatCount";
import { listOf, plainSize } from "../server/words";
import BackupDialog from "./BackupDialog";
import { Names, NotEncrypted, type Go } from "./BackupParts";
import { leftOutOf, momentIn } from "./backupText";
import FilePassword, { isFilePassword } from "./FilePassword";

type DownloadDialogProps = {
  backup: Backup;
  csrf: string;
  go: Go;
  returnFocusRef: RefObject<HTMLElement | null>;
  onReady: (ticket: DownloadTicket) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

/** What the file has and has not, and the password that locks it. */
export default function DownloadDialog({ backup, csrf, go, onReady, ...rest }: DownloadDialogProps) {
  const [password, setPassword] = useState("");
  const open = isPrivateConnection();
  const { databases, redis, outside } = backup;
  const holds = [
    databases.length > 0 ? `${countOf(databases.length, "database")} with their users and passwords` : "",
    redis ? "Redis" : "",
    "the records of Redgres",
  ].filter(Boolean);
  const lacking = leftOutOf(backup).map(({ name }) => name);
  const foreign = outside.filter(({ kind }) => kind === "database").map(({ name }) => name);
  return (
    <BackupDialog<DownloadTicket>
      {...rest}
      title="Download this backup?"
      intro={
        <>
          One file with everything that a new server needs: {listOf(holds)}. It is from {momentIn(backup.made_at)}, and{" "}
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
          {lacking.length > 0 ? (
            <p>
              <Names values={lacking} /> could not be saved and {lacking.length === 1 ? "is" : "are"} not in the file.
            </p>
          ) : null}
          {foreign.length > 0 ? (
            <p>
              {foreign.length === 1 ? "1 database was" : `${foreign.length} databases were`} made outside Redgres and{" "}
              {foreign.length === 1 ? "is" : "are"} not in the file: <Names values={foreign} />
            </p>
          ) : null}
          <p>Not in it: the domain, and files that your applications keep on this server.</p>
          {open ? <FilePassword fresh first value={password} submitting={submitting} onChange={setPassword} /> : null}
        </>
      )}
    </BackupDialog>
  );
}
