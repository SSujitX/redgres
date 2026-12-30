import { useId, useRef, useState, type RefObject } from "react";
import { beginFile, openFile, type BackupFile, type FilePlace } from "../../api/backups";
import FileInput from "../../components/FileInput";
import { isPrivateConnection } from "../../connection";
import { displayText } from "../../text/displayText";
import { plainSize } from "../server/words";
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
export const useless = ["not_a_backup", "damaged", "newer", "differs"];

/** All of it is on the server and can be opened, also when that did not work before. */
export function isHere({ state, failed }: BackupFile): boolean {
  return state === "complete" || (state === "failed" && !useless.includes(failed));
}

/** Brings a downloaded file back. The one that is here already needs only its passwords. */
export default function OpenFileDialog({ file, csrf, go, onStarted, ...rest }: OpenFileDialogProps) {
  const otherId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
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
      title={here ? "Open this backup" : goesOn ? "Go on with this file" : "Upload a backup"}
      intro={
        here ? (
          <>
            <span className="identifier">{displayText(here.name)}</span> is on the server already and does not have to be uploaded again.
          </>
        ) : goesOn ? (
          <>
            Choose <span className="identifier">{displayText(goesOn.name)}</span> again, and it goes on where it stopped. The same backup downloaded a second
            time is another file, and is uploaded from the beginning.
          </>
        ) : (
          "A file that you downloaded here or on another server. It then stands in the list for a week, and you can restore from it."
        )
      }
      confirm={here ? "Open" : "Upload"}
      incomplete={password === "" || (!here && chosen === null)}
      refusal={open ? undefined : <NotEncrypted go={go} />}
      send={send}
      onDone={() => onStarted(here && { ...here, state: "opening", failed: "" })}
    >
      {(submitting) =>
        open ? (
          <>
            {here ? null : (
              <div className="backup-choose">
                <FileInput ref={inputRef} label="File" onFile={setChosen} />
                <button
                  type="button"
                  className="text-button"
                  data-autofocus
                  aria-disabled={submitting || undefined}
                  aria-describedby={other ? otherId : undefined}
                  onClick={() => submitting || inputRef.current?.click()}
                >
                  {chosen ? "Choose another file" : "Choose file"}
                </button>
                <p role="status">
                  {chosen ? (
                    <>
                      <span className="identifier">{displayText(chosen.name)}</span>, {plainSize(chosen.size)}
                    </>
                  ) : null}
                </p>
                {other ? (
                  <p id={otherId} className="field-hint" role="status">
                    This is another file, so it is uploaded from the beginning.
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
