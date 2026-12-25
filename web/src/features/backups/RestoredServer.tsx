import { useEffect, useState } from "react";
import { fetchBackups, type RestoreRun } from "../../api/backups";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SectionId, SettingsPart } from "../../nav";
import { restoreOnly } from "../auth/commands";
import { Name, Names } from "./BackupParts";
import { canStillCome, momentIn, sinceMs, whyAway } from "./backupText";
import { LeftOut } from "./RunPanels";

/** So long the opened files stay on the server, and single databases can be added from them. */
const filesStay = 86_400_000;
/** After this the new server is no news on any browser. */
const newsFor = 30 * filesStay;

const closedKey = "redgres-restored-closed";

/** The backup, and not the restore: adding a database that was missing is another restore of the same backup. */
function isClosed(backup: string): boolean {
  try {
    return window.localStorage.getItem(closedKey) === backup;
  } catch {
    return false;
  }
}

function rememberClosed(backup: string) {
  try {
    window.localStorage.setItem(closedKey, backup);
  } catch {
    // It comes back with the next visit.
  }
}

type RestoredServerProps = {
  asked: number;
  onNavigate: (id: SectionId) => void;
  onOpenSettings: (part: SettingsPart) => void;
};

/** After everything of another server came to this one: what is missing, and what only the owner can do. */
export default function RestoredServer({ asked, onNavigate, onOpenSettings }: RestoredServerProps) {
  const [run, setRun] = useState<RestoreRun | null>(null);
  const [closed, setClosed] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    fetchBackups(true, controller.signal)
      .then(({ backups }) => {
        if (!controller.signal.aborted && backups) {
          setRun(backups.restore);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [asked]);

  if (run?.what !== "everything" || run.running || run.waiting || run.failed || !run.ended_at) {
    return null;
  }
  const ago = sinceMs(run.ended_at);
  if (ago > newsFor || closed === run.backup_id || isClosed(run.backup_id)) {
    return null;
  }
  const away = run.databases.filter(({ failed }) => failed !== "");
  const canCome = away.filter(canStillCome).map(({ name }) => name);
  const renewed = run.databases.filter(({ failed, new_password }) => failed === "" && new_password).map(({ name }) => name);
  return (
    <section className={away.length > 0 ? "care-run restored-server restored-partly" : "care-run restored-server"} aria-labelledby="restored-server">
      <h2 id="restored-server" className="care-run-title">
        <Icon name={away.length > 0 ? "warning" : "check"} size={18} />
        <span>Restored from the backup of {run.backup_at ? momentIn(run.backup_at) : "another server"}</span>
      </h2>
      {away.length > 0 ? (
        <div className="restored-away">
          <p>{away.length === 1 ? "One database did not come back:" : "Some databases did not come back:"}</p>
          <ul>
            {away.map((one) => (
              <li key={one.name}>
                <Name value={one.name} />. {whyAway(one)}
              </li>
            ))}
          </ul>
          {canCome.length > 0 ? (
            ago < filesStay ? (
              <>
                <p>
                  When that is put right, this adds <Names values={canCome} /> from the same file. It works for a day after the restore.
                </p>
                <CopyCommand text={restoreOnly(canCome)} label="Copy the command that adds what is missing" />
              </>
            ) : (
              <p>
                When that is put right, open the backup file under{" "}
                <button type="button" className="doc-link" onClick={() => onNavigate("backups")}>
                  Backups
                </button>{" "}
                and restore <Names values={canCome} /> from there.
              </p>
            )
          ) : null}
        </div>
      ) : null}
      {renewed.length > 0 ? (
        <p className="care-run-step">
          <Names values={renewed} /> {renewed.length === 1 ? "has" : "have"} a new password, which your application needs.{" "}
          <button type="button" className="doc-link" onClick={() => onNavigate("postgres")}>
            Databases
          </button>{" "}
          shows {renewed.length === 1 ? "it" : "them"}.
        </p>
      ) : null}
      <LeftOut run={run} />
      <p className="care-run-step">Still to do:</p>
      <ol>
        <li>Look at your applications. {renewed.length > 0 ? "The other users" : "Users"} and passwords are the same as on the old server.</li>
        <li>
          Connect your domain under{" "}
          <button type="button" className="doc-link" onClick={() => onNavigate("domain")}>
            Domain & Network
          </button>
          . Disconnect it on the old server first, or turn that server off.
        </li>
        <li>
          If applications run on other computers, let them in under{" "}
          <button type="button" className="doc-link" onClick={() => onOpenSettings("postgres")}>
            Settings
          </button>
          .
        </li>
        <li>
          If you used{" "}
          <button type="button" className="doc-link" onClick={() => onNavigate("api-keys")}>
            API keys
          </button>
          , make new ones. The old ones stay behind.
        </li>
      </ol>
      <button
        type="button"
        className="text-button"
        onClick={(event) => {
          // The button goes away, and the focus stays on the page.
          event.currentTarget.closest("main")?.focus({ preventScroll: true });
          rememberClosed(run.backup_id);
          setClosed(run.backup_id);
        }}
      >
        Done
      </button>
    </section>
  );
}
