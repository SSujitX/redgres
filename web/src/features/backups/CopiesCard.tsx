import { useRef, useState } from "react";
import type { Backup } from "../../api/backups";
import { errorMessage } from "../../api/client";
import { sendCopy, type Copies } from "../../api/copies";
import CopyCommand from "../../components/CopyCommand";
import ProgressBar from "../../components/ProgressBar";
import { headingPlace } from "../docs/places";
import { sizeOf } from "../server/words";
import { repair } from "../server/MissingHelper";
import { newestToSend } from "./backupText";
import { Said, WayButton, type Go } from "./BackupParts";
import { CopiesPlaceDialog, CopiesRestDialog, EndCopiesDialog, StartCopiesDialog } from "./CopiesDialogs";
import { copiesHeading, copyState, keptThere, nextTry, placePhrase, placeTrouble } from "./copiesText";
import type { Taken } from "./useBackups";

type CopiesCardProps = {
  copies: Copies;
  backups: Backup[];
  /** Databases that nobody made with Redgres. */
  outside: readonly string[];
  csrf: string;
  go: Go;
  look: () => void;
  accept: (taken: Taken) => void;
};

type Open = "" | "start" | "place" | "rest" | "end";

/** What the server sends to another place by itself, and what became of the last one. */
export default function CopiesCard({ copies, backups, outside, csrf, go, look, accept }: CopiesCardProps) {
  const [open, setOpen] = useState<Open>("");
  const [asking, setAsking] = useState(false);
  /** Why nothing was sent just now. */
  const [refusal, setRefusal] = useState("");
  const opener = useRef<HTMLElement | null>(null);
  const { on, place, last, good } = copies;
  const newest = newestToSend(backups);
  const running = last?.running === true;
  const why = !running && last?.failed ? placeTrouble(last.failed, last.detail, place) : "";
  const notDeleted = copies.not_deleted ? placeTrouble(copies.not_deleted, "", place) : "";

  /** The page shows at once what the server begins with, and asks until it has ended. */
  function takeOver(next: Copies, again = false) {
    const sends = next.on && newest !== undefined && (again || next.good?.backup_id !== newest.id);
    setRefusal("");
    accept({ copies: sends ? { ...next, last: started(newest) } : next });
    setOpen("");
  }

  async function send() {
    setAsking(true);
    setRefusal("");
    const result = await sendCopy(csrf).catch(() => null);
    setAsking(false);
    if (result?.status === 202) {
      takeOver(copies, true);
      return;
    }
    const reason = result?.body.error?.fields?.reason;
    setRefusal(
      reason === "there"
        ? "The newest backup is there already."
        : reason === "running"
          ? ""
          : errorMessage(result?.body ?? {}, "The server did not take the request."),
    );
    look();
  }

  const ask = (next: Open) => (event: { currentTarget: HTMLElement }) => {
    opener.current = event.currentTarget;
    setOpen(next);
  };
  const dialog = { copies, csrf, go, returnFocusRef: opener, onOutdated: look, onCancel: () => setOpen("") };

  return (
    <section className="care-section" aria-labelledby="backup-copies">
      <div className="care-head">
        <h2 id="backup-copies" tabIndex={-1}>
          Copies away from this server
        </h2>
        {!copies.available ? null : on ? (
          <button type="button" className="text-button" aria-disabled={asking || running || undefined} onClick={() => asking || running || void send()}>
            Copy now
          </button>
        ) : (
          <button type="button" className="text-button" onClick={ask("start")}>
            Set up
          </button>
        )}
      </div>

      {!copies.available ? (
        <div className="form-warning copies-note">
          <p>{on ? "The helper that sends the copies is missing, so none leaves this server." : "The helper that sends copies is missing on this server."}</p>
          <p>Installing the same version of Redgres again adds what is missing. Your data and settings stay.</p>
          <CopyCommand text={repair} label="Copy the command that installs it again" />
        </div>
      ) : null}
      {why || notDeleted ? (
        <div className="form-warning copies-note">
          {why ? (
            <p>
              The last copy did not work. {why}
              {last ? nextTry(last) : ""}
              <WayButton way={last?.failed === "storage_failed" || last?.failed === "internal" ? "logs" : undefined} go={go} />
            </p>
          ) : null}
          {notDeleted ? <p>Old copies could not be deleted there. {notDeleted}</p> : null}
        </div>
      ) : null}

      {on ? (
        <>
          <p className="care-state" role="status">
            {copyState(last, good, backups)}
            {refusal ? ` ${refusal}` : ""}
          </p>
          {running && last ? <ProgressBar label="Sent" value={last.sent} of={last.bytes} text={sizeOf(last.sent, last.bytes)} /> : null}
          <dl className="fact-list copies-facts">
            <div>
              <dt>Place</dt>
              <dd>{place ? <Said text={placePhrase(place)} /> : null}</dd>
            </div>
            <div>
              <dt>Kept there</dt>
              <dd>{keptThere(copies.keep_days)}</dd>
            </div>
            <div>
              <dt>Sent</dt>
              <dd>{copies.after_own ? "Every backup" : "Automatic backups, not those that you make by hand"}</dd>
            </div>
          </dl>
          {copies.available ? (
            <p className="backup-ways copies-ways">
              <button type="button" className="link-button" onClick={ask("place")}>
                Change the place
              </button>
              <button type="button" className="link-button" onClick={ask("rest")}>
                Change how they are kept
              </button>
              <button type="button" className="link-button" onClick={ask("end")}>
                Turn off
              </button>
              <button type="button" className="link-button" onClick={() => go.onSelectArticle("backups", headingPlace(copiesHeading))}>
                Bring one back
              </button>
            </p>
          ) : null}
        </>
      ) : copies.available ? (
        <p className="care-state">
          Redgres can send every backup to a storage with S3 or to a server with SFTP, locked with a password of yours. It is then still there when this server
          is lost.
        </p>
      ) : null}

      {open === "start" ? <StartCopiesDialog {...dialog} outside={outside} onSaved={takeOver} /> : null}
      {open === "place" ? <CopiesPlaceDialog {...dialog} onSaved={takeOver} /> : null}
      {open === "rest" ? <CopiesRestDialog {...dialog} onSaved={takeOver} /> : null}
      {open === "end" ? <EndCopiesDialog {...dialog} onSaved={takeOver} /> : null}
    </section>
  );
}

/** What the page shows of a copy until the server says something about it itself. */
function started({ id, made_at, file_bytes }: Backup): Copies["last"] {
  return {
    backup_id: id,
    backup_at: made_at,
    name: "",
    running: true,
    started_at: new Date().toISOString(),
    ended_at: null,
    bytes: file_bytes ?? 0,
    sent: 0,
    failed: "",
    detail: "",
    again: null,
  };
}
