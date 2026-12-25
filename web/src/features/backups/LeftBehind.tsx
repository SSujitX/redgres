import type { DeletedDatabase, Kept } from "../../api/backups";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { plainSize } from "../server/words";
import { Name } from "./BackupParts";
import { dayOf, momentIn } from "./backupText";

type KeptListProps = {
  kept: Kept[];
  /** Something runs that these would have to wait for. */
  waits: boolean;
  /** Without the helper on the server nothing of this can be done. */
  readOnly: boolean;
  onOpen: (name: string) => void;
  onExchange: (kept: Kept, opener: HTMLElement) => void;
  onDelete: (kept: Kept, opener: HTMLElement) => void;
};

/** What restores left behind: the way back, or a copy that nothing uses. */
export function KeptList({ kept, waits, readOnly, onOpen, onExchange, onDelete }: KeptListProps) {
  return (
    <section className="care-section" aria-labelledby="backup-kept">
      <h2 id="backup-kept" tabIndex={-1}>
        Kept from a restore
      </h2>
      <ul className="backup-kept">
        {kept.map((one) => {
          const redis = one.what === "redis";
          const name = redis ? "the kept Redis data" : displayText(one.name);
          const exchange = one.state === "before" ? "Undo" : redis ? "Use it again" : "Put it in place";
          return (
            <li key={one.id}>
              <KeptText kept={one} />
              {readOnly ? null : (
                <div className="backup-kept-actions">
                  {one.state === "copy" && one.what === "database" ? (
                    <button type="button" className="text-button" aria-label={`Open it: ${name}`} onClick={() => onOpen(one.name)}>
                      Open it
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="text-button"
                    aria-disabled={waits || undefined}
                    onClick={(event) => waits || onExchange(one, event.currentTarget)}
                    aria-label={one.state === "before" ? `Undo the restore of ${redis ? "Redis" : displayText(one.of)}` : `${exchange}: ${name}`}
                  >
                    {exchange}
                  </button>
                  <button
                    type="button"
                    className="danger-button danger-button-quiet"
                    aria-disabled={waits || undefined}
                    aria-label={`Delete ${name}`}
                    onClick={(event) => waits || onDelete(one, event.currentTarget)}
                  >
                    Delete
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function KeptText({ kept: { what, state, name, of, state_at, present_at, made_at, size_bytes, keys } }: { kept: Kept }) {
  const redis = what === "redis";
  const size = redis && keys > 0 ? `${countOf(keys, "key")}, ${plainSize(size_bytes)}` : plainSize(size_bytes);
  if (state === "copy") {
    return (
      <p>
        {redis ? (
          <>These are the keys of Redis as they were {momentIn(state_at)}. Nothing uses them.</>
        ) : (
          <>
            <Name value={name} /> is a copy of <Name value={of} /> from a backup of {momentIn(state_at)}. No application uses it.
          </>
        )}{" "}
        <span className="backup-size">{size}</span>
      </p>
    );
  }
  return (
    <p>
      {redis ? "Redis" : <Name value={of} />} was replaced {momentIn(made_at)}
      {present_at ? `, by the backup from ${momentIn(present_at)}` : ""}.{" "}
      {redis ? (
        "The data from before is kept."
      ) : (
        <>
          The database from before is kept as <Name value={name} />.
        </>
      )}{" "}
      <span className="backup-size">{size}</span>
    </p>
  );
}

type DeletedListProps = {
  deleted: DeletedDatabase[];
  waits: boolean;
  readOnly: boolean;
  onBringBack: (name: string, opener: HTMLElement) => void;
};

/** Databases that are gone and can come back, for whoever deleted one by mistake. */
export function DeletedList({ deleted, waits, readOnly, onBringBack }: DeletedListProps) {
  return (
    <section className="care-section" aria-labelledby="backup-deleted">
      <h2 id="backup-deleted" tabIndex={-1}>
        Deleted databases
      </h2>
      <ul className="backup-kept">
        {deleted.map(({ name, at, until }) => (
          <li key={name}>
            <p>
              <Name value={name} /> can come back as it was {momentIn(at)}. Its last backup stays until {dayOf(until)}.
            </p>
            {readOnly ? null : (
              <div className="backup-kept-actions">
                <button
                  type="button"
                  className="text-button"
                  aria-label={`Bring it back: ${displayText(name)}`}
                  aria-disabled={waits || undefined}
                  onClick={(event) => waits || onBringBack(name, event.currentTarget)}
                >
                  Bring it back
                </button>
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
