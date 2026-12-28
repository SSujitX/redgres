import { useState, type RefObject } from "react";
import { askForFile, type Backup, type DownloadTicket } from "../../api/backups";
import { isPrivateConnection } from "../../connection";
import { countOf } from "../../text/formatCount";
import { listOf, plainSize } from "../server/words";
import BackupDialog from "./BackupDialog";
import { BroughtIn, NotEncrypted, Said, type Go } from "./BackupParts";
import { lacksOf, leftOutOf, momentIn, notRestored, testOfRedis, untriedOf, whyMissing, whyUntested, whyWithout, type Phrase } from "./backupText";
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
  }
  if (testOfRedis(backup) === "failed") {
    return "The copy of Redis in it did not pass its test. This file may not bring the keys back.";
  }
  const untried = untriedOf(backup);
  if (untried.length > 0) {
    return ["Nobody has tested whether ", untried, " can be restored: there was not enough room for the test."];
  }
  return whyUntested(backup) ? "Nobody has tested whether the copy of Redis can be restored." : "";
}

/** What the file has and has not, and the password that locks it. */
export default function DownloadDialog({ backup, running, csrf, go, onReady, ...rest }: DownloadDialogProps) {
  const [password, setPassword] = useState("");
  const open = isPrivateConnection();
  const { databases, redis, outside, without } = backup;
  const holds = [
    databases.length > 0 ? `${countOf(databases.length, "database")} with their users and passwords` : "",
    redis ? "Redis" : "",
    without.some(({ part }) => part === "records") ? "" : "the records of Redgres",
  ].filter(Boolean);
  const lacking = lacksOf(backup);
  const reasons = [...leftOutOf(backup).map(({ reason }) => whyMissing(reason)), ...without.map(whyWithout)];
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
          {doubted || lacking.length > 0 || foreign.length > 0 ? (
            <div className="form-warning backup-against">
              {doubted ? (
                <p>
                  <Said text={doubted} />
                </p>
              ) : null}
              {lacking.length > 0 ? (
                <p>
                  This backup is without <Said text={lacking} />: {reasons.length === 1 ? reasons[0] : "they could not be saved"}.
                </p>
              ) : null}
              {foreign.length > 0 ? (
                <p>
                  <BroughtIn names={foreign} lacking="This file is" go={go} />
                </p>
              ) : null}
            </div>
          ) : null}
          <p>Never in it: the domain, and files that your applications keep on this server.</p>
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
