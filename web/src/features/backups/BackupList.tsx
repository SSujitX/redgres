import { useLayoutEffect, useRef, useState } from "react";
import type { Backup } from "../../api/backups";
import { plainSize } from "../server/words";
import { Said } from "./BackupParts";
import { contentsOf, lacksOf, moment, momentIn, originOf, testOf, whyUntested } from "./backupText";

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

/** A week has fewer, so only a long list is cut. */
const shortList = 10;

export default function BackupList({ backups, onlyDownload, waits, onRestore, onDownload, onDelete }: BackupListProps) {
  const [all, setAll] = useState(false);
  const listRef = useRef<HTMLUListElement>(null);
  // What was opened from a file is why somebody looks, however old it is.
  const some = backups.filter(({ by }, index) => index < shortList || by === "file");
  // One more row takes no more room than the button.
  const shown = all || backups.length <= some.length + 1 ? backups : some;
  const firstNew = backups.findIndex((backup) => !some.includes(backup));

  // The button is gone then, and the next Tab goes on in the first row that was not there.
  useLayoutEffect(() => {
    if (all) {
      listRef.current?.querySelectorAll<HTMLElement>(":scope > li")[firstNew]?.focus({ preventScroll: true });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only the press moves the focus, and not a backup that comes or goes later
  }, [all]);

  return (
    <>
      <div className="backup-row backup-list-head" aria-hidden="true">
        <span>When</span>
        <span>Contains</span>
        <span className="metric">Size</span>
        <span>Restore test</span>
      </div>
      <ul ref={listRef} className="backup-list" aria-label="Backups on this server">
        {shown.map((backup) => {
          const at = momentIn(backup.made_at);
          const { text, mark } = testOf(backup);
          const lacking = lacksOf(backup);
          const untested = whyUntested(backup);
          const origin = originOf(backup);
          return (
            <li key={backup.id} className="backup-row" tabIndex={-1}>
              <div className="backup-made">
                <h3>{moment(backup.made_at)}</h3>
                {origin ? (
                  <p className="backup-note">
                    <Said text={origin} />
                  </p>
                ) : null}
              </div>
              <p>
                <Label words="Contains" />
                <span>
                  {contentsOf(backup)}
                  {lacking.length > 0 ? (
                    <span className="backup-note backup-lacks">
                      Without <Said text={lacking} />
                    </span>
                  ) : null}
                </span>
              </p>
              <p className="metric">
                <Label words="Size" />
                <span>{plainSize(backup.size_bytes)}</span>
              </p>
              <p>
                <Label words="Restore test" />
                <span>
                  <span className={marks[mark]}>{text}</span>
                  {untested ? <span className="backup-note backup-lacks">{untested}</span> : null}
                </span>
              </p>
              <div className={onlyDownload ? "backup-actions backup-actions-one" : "backup-actions"}>
                {onlyDownload ? null : (
                  <Act words="Restore" about={`Restore from the backup of ${at}`} waits={waits.restore} onPress={(from) => onRestore(backup, from)} />
                )}
                {backup.file_bytes === null ? null : (
                  <Act words="Download" about={`Download the backup of ${at}`} waits={waits.download} onPress={(from) => onDownload(backup, from)} />
                )}
                {onlyDownload || backup.newest_good ? null : (
                  <Act words="Delete" about={`Delete the backup of ${at}`} waits={waits.remove} onPress={(from) => onDelete(backup, from)} />
                )}
              </div>
            </li>
          );
        })}
      </ul>
      {shown.length < backups.length ? (
        <p className="care-more">
          <button type="button" className="link-button" onClick={() => setAll(true)}>
            Show all {backups.length}
          </button>
        </p>
      ) : null}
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
