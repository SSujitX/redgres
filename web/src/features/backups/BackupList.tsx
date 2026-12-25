import type { Backup } from "../../api/backups";
import { plainSize } from "../server/words";
import { Names } from "./BackupParts";
import { contentsOf, leftOutOf, moment, momentIn, originOf, testOf } from "./backupText";

/** The marks that the whole console uses: a word, and a shape beside it. */
const marks = { good: "status-ok", bad: "status-unavailable", unknown: "not-connected" };

export type BackupActions = {
  onRestore: (backup: Backup, opener: HTMLElement) => void;
  onDownload: (backup: Backup, opener: HTMLElement) => void;
  onDelete: (backup: Backup, opener: HTMLElement) => void;
};

type BackupListProps = BackupActions & {
  backups: Backup[];
  /** Nothing on this server can carry it out. What is there can still be downloaded. */
  onlyDownload: boolean;
  /** Something runs that these would have to wait for. */
  waits: { restore: boolean; download: boolean; remove: boolean };
};

export default function BackupList({ backups, onlyDownload, waits, onRestore, onDownload, onDelete }: BackupListProps) {
  return (
    <>
      <div className="backup-row backup-list-head" aria-hidden="true">
        <span>When</span>
        <span>Contains</span>
        <span className="metric">Size</span>
        <span>Restore test</span>
      </div>
      <ul className="backup-list" aria-label="Backups on this server">
        {backups.map((backup) => {
          const at = momentIn(backup.made_at);
          const { text, mark } = testOf(backup);
          const lacking = leftOutOf(backup).map(({ name }) => name);
          const origin = originOf(backup);
          return (
            <li key={backup.id} className="backup-row">
              <div className="backup-made">
                <h3>{moment(backup.made_at)}</h3>
                {origin ? <p className="backup-note">{origin}</p> : null}
              </div>
              <p>
                <Label words="Contains" />
                <span>
                  {contentsOf(backup)}
                  {lacking.length > 0 ? <span className="backup-note backup-lacks">
                      Without <Names values={lacking} />
                    </span> : null}
                </span>
              </p>
              <p className="metric">
                <Label words="Size" />
                <span>{plainSize(backup.size_bytes)}</span>
              </p>
              <p>
                <Label words="Restore test" />
                <span className={marks[mark]}>{text}</span>
              </p>
              <div className={onlyDownload ? "backup-actions backup-actions-one" : "backup-actions"}>
                {onlyDownload ? null : (
                  <Act words="Restore" about={`Restore from the backup of ${at}`} waits={waits.restore} onPress={(from) => onRestore(backup, from)} />
                )}
                {backup.file_bytes === null ? null : (
                  <Act words="Download" about={`Download the backup of ${at}`} waits={waits.download} onPress={(from) => onDownload(backup, from)} />
                )}
                {onlyDownload ? null : (
                  <Act words="Delete" about={`Delete the backup of ${at}`} waits={waits.remove} onPress={(from) => onDelete(backup, from)} />
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </>
  );
}

/** For the eyes only where no head stands above the values. */
function Label({ words }: { words: string }) {
  return <span className="backup-label">{words} </span>;
}

function Act({ words, about, waits, onPress }: { words: string; about: string; waits: boolean; onPress: (opener: HTMLElement) => void }) {
  return (
    <button
      type="button"
      className={`text-button quiet-button backup-act-${words.toLowerCase()}`}
      aria-label={about}
      aria-disabled={waits || undefined}
      onClick={(event) => waits || onPress(event.currentTarget)}
    >
      {words}
    </button>
  );
}
