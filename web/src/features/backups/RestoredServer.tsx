import { useEffect, useState } from "react";
import { fetchBackups, type Moved } from "../../api/backups";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import type { SectionId, SettingsPart } from "../../nav";
import { restoreOnly } from "../auth/commands";
import { headingPlace } from "../docs/places";
import { Name, Names } from "./BackupParts";
import { canStillCome, isHypertable, momentIn, sinceMs, whyAway } from "./backupText";
import { LeftOut } from "./RunPanels";

/** After this the new server is no news on any browser. */
const newsFor = 30 * 86_400_000;

const closedKey = "redgres-restored-closed";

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
  onSelectArticle: (id: string, place?: string) => void;
};

/** After everything of another server came to this one: what is missing, and what only the owner can do. */
export default function RestoredServer({ asked, onNavigate, onOpenSettings, onSelectArticle }: RestoredServerProps) {
  const [moved, setMoved] = useState<Moved | null>(null);
  const [closed, setClosed] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    fetchBackups(true, controller.signal)
      .then(({ backups }) => {
        if (!controller.signal.aborted && backups) {
          setMoved(backups.moved);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [asked]);

  if (!moved || sinceMs(moved.ended_at) > newsFor || closed === moved.backup_id || isClosed(moved.backup_id)) {
    return null;
  }
  const away = moved.databases.filter(({ failed }) => failed !== "");
  const later = away.filter(canStillCome);
  const laterNames = later.map(({ name }) => name);
  /** Nothing is in the way of what the owner left out himself. */
  const free = later.every(({ failed }) => failed === "not_started");
  const inTime = sinceMs(moved.files_until) < 0;
  const renewed = moved.databases.filter(({ failed, new_password }) => failed === "" && new_password).map(({ name }) => name);
  return (
    <section className={away.length > 0 ? "care-run restored-server restored-partly" : "care-run restored-server"} aria-labelledby="restored-server">
      <h2 id="restored-server" className="care-run-title">
        <Icon name={away.length > 0 ? "warning" : "check"} size={18} />
        <span>Restored from the backup of {moved.backup_at ? momentIn(moved.backup_at) : "another server"}</span>
      </h2>
      {away.length > 0 ? (
        <div className="restored-away">
          <p>{away.length === 1 ? "One database did not come back:" : "Some databases did not come back:"}</p>
          <ul>
            {away.map((one) => (
              <li key={one.name}>
                <Name value={one.name} />. {whyAway(one)}
                {one.failed === "dump_refused" ? (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="doc-link"
                      onClick={() => onSelectArticle("restore-by-hand", isHypertable(one.detail) ? headingPlace("A database with TimescaleDB") : undefined)}
                    >
                      What to do
                    </button>
                  </>
                ) : null}
              </li>
            ))}
          </ul>
          {later.length > 0 ? (
            <p>
              <Names values={laterNames} /> can still come back{free ? "" : " when nothing is in the way any more"}.{" "}
              {inTime ? (
                `This command works until ${momentIn(moved.files_until)}:`
              ) : (
                <>
                  Open the backup file under{" "}
                  <button type="button" className="doc-link" onClick={() => onNavigate("backups")}>
                    Backups
                  </button>{" "}
                  and restore from there.
                </>
              )}
            </p>
          ) : null}
          {later.length > 0 && inTime ? <CopyCommand text={restoreOnly(laterNames)} label="Copy the command that adds what is missing" /> : null}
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
      <LeftOut run={moved} onSelectArticle={onSelectArticle} />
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
          rememberClosed(moved.backup_id);
          setClosed(moved.backup_id);
        }}
      >
        Done
      </button>
    </section>
  );
}
