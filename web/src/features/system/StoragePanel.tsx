import LoadProblem from "../../components/LoadProblem";
import type { SettingsPart } from "../../nav";
import { formatLimit, formatSize } from "../../text/formatBytes";
import { headingPlace } from "../docs/places";
import Missing from "../settings/Missing";
import { useStorage } from "./useStorage";

const lowShare = 0.1;

type StoragePanelProps = {
  refreshNonce?: number;
  /** The page already says at its top that something did not load, with the button for all of it. */
  toldAbove?: boolean;
  onOpenSettings?: (part: SettingsPart) => void;
  onSelectArticle?: (id: string, place?: string) => void;
};

/** Whether there is space on the disk. How much the records take of it is a setting. */
export default function StoragePanel({
  refreshNonce = 0,
  toldAbove = false,
  onOpenSettings,
  onSelectArticle,
}: StoragePanelProps) {
  const { storage, error, readAgain } = useStorage(refreshNonce);
  const disk = storage?.disk && storage.disk.total_bytes > 0 ? storage.disk : null;
  const freeShare = disk ? disk.free_bytes / disk.total_bytes : 1;
  const low = freeShare < lowShare;

  return (
    <section className="storage-panel" aria-labelledby="storage-heading">
      <h2 id="storage-heading" tabIndex={-1}>
        Disk space
      </h2>
      {error && toldAbove && !storage ? <Missing>The space on the disk is not loaded.</Missing> : null}
      {error && !toldAbove ? <LoadProblem text={error} onRetry={readAgain} /> : null}
      {low ? (
        <p className="form-warning" role="alert">
          {freeShare < 0.01 ? "Less than 1%" : `Only ${Math.floor(freeShare * 100)}%`} of the disk is free. PostgreSQL stops
          when the disk is full.{" "}
          <button
            type="button"
            className="doc-link"
            onClick={() => onSelectArticle?.("disk-space", headingPlace("If the disk is full"))}
          >
            What to do
          </button>
        </p>
      ) : null}
      {storage ? (
        <>
          <div className="storage-disk">
            <p className={disk ? "storage-free metric" : "muted-copy"}>
              {disk
                ? `${formatSize(disk.free_bytes)} free of ${formatSize(disk.total_bytes)}`
                : "The size of the disk cannot be read right now."}
            </p>
            {disk ? (
              <div className={low ? "storage-bar storage-bar-low" : "storage-bar"} aria-hidden="true">
                <span style={{ width: `${(1 - freeShare) * 100}%` }} />
              </div>
            ) : null}
          </div>
          <p className="storage-note muted-copy">
            Server logs may take up to {formatLimit(storage.logs.limit_mb)} of it.{" "}
            <button type="button" className="doc-link" onClick={() => onOpenSettings?.("records")}>
              Change the limit
            </button>
          </p>
        </>
      ) : error ? null : (
        <>
          <p className="visually-hidden" role="status">
            Loading disk space.
          </p>
          <div className="storage-disk" aria-hidden="true">
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
          <span className="loading-line storage-note" aria-hidden="true" />
        </>
      )}
    </section>
  );
}
