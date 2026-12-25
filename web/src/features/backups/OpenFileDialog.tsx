import { useId, useState, type RefObject } from "react";
import { beginFile, openFile, type BackupFile, type FilePlace } from "../../api/backups";
import { isPrivateConnection } from "../../connection";
import { displayText } from "../../text/displayText";
import BackupDialog from "./BackupDialog";
import { NotEncrypted, type Go } from "./BackupParts";
import FilePassword from "./FilePassword";
import { fileSender } from "./fileSender";

type OpenFileDialogProps = {
  /** One of which the server has something already. */
  file: BackupFile | null;
  csrf: string;
  go: Go;
  returnFocusRef: RefObject<HTMLElement | null>;
  /** It is on its way, or the server has begun to check it. */
  onStarted: (file: BackupFile | null) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

/** After these the server has no use for what it has of the file. */
const useless = ["not_a_backup", "damaged", "newer"];

/** All of it is on the server and can be opened, also when that did not work before. */
export function isHere({ state, failed }: BackupFile): boolean {
  return state === "complete" || (state === "failed" && !useless.includes(failed));
}

/** Brings a downloaded file back. The one that is here already needs only its passwords. */
export default function OpenFileDialog({ file, csrf, go, onStarted, ...rest }: OpenFileDialogProps) {
  const id = useId();
  const [chosen, setChosen] = useState<File | null>(null);
  const [password, setPassword] = useState("");
  const here = file !== null && isHere(file) ? file : null;
  const goesOn = file?.state === "sending" ? file : null;
  const other = goesOn && chosen && (chosen.name !== goesOn.name || chosen.size !== goesOn.size_bytes);
  const open = isPrivateConnection();

  async function send(ownerPassword: string) {
    if (here) {
      return openFile(here.id, password, ownerPassword, csrf);
    }
    // The button waits for a file.
    const place = await beginFile(chosen as File, csrf);
    if (place.body.id) {
      fileSender.send(place.body, chosen as File, password, ownerPassword, csrf);
    }
    return place;
  }

  return (
    <BackupDialog<FilePlace>
      {...rest}
      title={goesOn ? "Go on with this file" : "Open a backup file"}
      intro={
        here ? (
          <>
            <span className="identifier">{displayText(here.name)}</span> is on the server already and does not have to be sent again.
          </>
        ) : goesOn ? (
          <>
            Choose <span className="identifier">{displayText(goesOn.name)}</span> again. It goes on where it stopped.
          </>
        ) : (
          "A file that you downloaded here or on another server. It then stands in the list for a week, and you can restore from it."
        )
      }
      confirm="Open file"
      incomplete={password === "" || (!here && chosen === null)}
      refusal={open ? undefined : <NotEncrypted go={go} />}
      send={send}
      onDone={() => onStarted(here && { ...here, state: "opening", failed: "" })}
    >
      {(submitting) =>
        open ? (
          <>
            {here ? null : (
              <div className="field-stack">
                <label htmlFor={id}>File</label>
                <input
                  id={id}
                  type="file"
                  data-autofocus
                  disabled={submitting}
                  aria-describedby={other ? `${id}-other` : undefined}
                  onChange={(event) => setChosen(event.target.files?.[0] ?? null)}
                />
                {other ? (
                  <p id={`${id}-other`} className="field-hint" role="status">
                    This is another file, so it is sent from the beginning.
                  </p>
                ) : null}
              </div>
            )}
            <FilePassword first={here !== null} value={password} submitting={submitting} onChange={setPassword} />
          </>
        ) : null
      }
    </BackupDialog>
  );
}
