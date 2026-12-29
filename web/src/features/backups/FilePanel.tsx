import { useState, type ReactNode } from "react";
import type { BackupFile } from "../../api/backups";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import RunningPanel from "../server/RunningPanel";
import { plainSize, sizeOf } from "../server/words";
import { Ended, WayButton, type Go } from "./BackupParts";
import { restoreReason, type Reason } from "./backupText";
import type { Sending, Upload } from "./fileSender";
import { isHere, useless } from "./OpenFileDialog";

type FilePanelProps = {
  /** What this window sends right now. */
  upload: Upload;
  /** What the server has of a file. */
  file: BackupFile | null;
  silentSince: number;
  busy: boolean;
  go: Go;
  onChoose: (opener: HTMLElement) => void;
  /** Ends the sending. What has arrived stays. */
  onStop: () => void;
  onForget: () => void;
};

const sendingSteps: Record<Sending["trouble"], string> = {
  "": "Keep this window open until all of it is there. You can look at other pages meanwhile.",
  lost: "The connection was lost. This goes on by itself when it is back.",
  refused: "The server cannot take the file right now. This page keeps trying.",
};

const goesOn = "Choose the same file again, and it goes on where it stopped.";

/** A backup file on its way in: being sent, waiting for its password, being checked, or refused. */
export default function FilePanel({ upload: { sending, error }, file, silentSince, busy, go, onChoose, onStop, onForget }: FilePanelProps) {
  if (sending) {
    const { name, received, size, trouble } = sending;
    return (
      <RunningPanel
        title={
          <>
            Uploading <FileName name={name} />
          </>
        }
        step={sendingSteps[trouble]}
        startedAt={null}
        share={{ label: "Uploaded", value: received, of: size, text: sizeOf(received, size) }}
        silentSince={0}
      >
        <Buttons>
          <button type="button" className="link-button" onClick={onStop}>
            Stop uploading
          </button>
        </Buttons>
      </RunningPanel>
    );
  }
  if (file === null) {
    return error ? (
      <Refused
        title="The file was not opened."
        reason={error}
        choose="Choose it again"
        file={null}
        busy={busy}
        go={go}
        onChoose={onChoose}
        onForget={onForget}
      />
    ) : null;
  }
  const name = <FileName name={file.name} />;
  if (file.state === "opening") {
    return (
      <RunningPanel
        title={<>Checking {name}</>}
        step="Every part of it is read and compared. You can close this page."
        startedAt={null}
        share={{ label: "Checked", value: file.done_bytes, of: file.size_bytes, text: sizeOf(Math.min(file.done_bytes, file.size_bytes), file.size_bytes) }}
        silentSince={silentSince}
      />
    );
  }
  if (file.state === "failed" && file.failed !== "wrong_password") {
    return (
      <Refused
        title={<>{name} was not opened.</>}
        reason={whyNot(file)}
        choose={isHere(file) ? "Open it" : "Choose a file"}
        file={file}
        busy={busy}
        go={go}
        onChoose={onChoose}
        onForget={onForget}
      />
    );
  }
  if (file.state === "sending") {
    const here = (
      <>
        {sizeOf(file.received_bytes, file.size_bytes)} of {name} are here
      </>
    );
    return (
      <section className={error ? "care-run care-run-failed" : "care-run"} aria-label="A file that is not complete">
        <p className="care-run-title" role={error ? "alert" : undefined}>
          <Icon name={error ? "error" : "info"} size={18} />
          <span>{error ? "The file was not uploaded completely." : here}</span>
        </p>
        {error ? <Why reason={error} go={go} /> : null}
        <p className="care-run-step">
          {error ? <>{here}. </> : null}
          {goesOn} What is here is removed after a day.
        </p>
        <Buttons>
          <ChooseButton words="Choose the file" busy={busy} onChoose={onChoose} />
          <ForgetButton file={file} onForget={onForget} />
        </Buttons>
      </section>
    );
  }
  const wrong = file.failed === "wrong_password" ? "This password does not open the file." : error?.text;
  return (
    <section className={wrong ? "care-run care-run-failed" : "care-run"} aria-label="A file that waits for its password">
      <p className="care-run-title" role={wrong ? "alert" : undefined}>
        <Icon name={wrong ? "error" : "lock"} size={18} />
        <span>{wrong || "The file is here and needs its password"}</span>
      </p>
      <p className="care-run-step">
        {name}, {plainSize(file.size_bytes)}. It does not have to be uploaded again.
      </p>
      <Buttons>
        <ChooseButton words={wrong ? "Type it again" : "Open it"} busy={busy} onChoose={onChoose} />
        <ForgetButton file={file} onForget={onForget} />
      </Buttons>
    </section>
  );
}

function FileName({ name }: { name: string }) {
  return <span className="identifier">{displayText(name)}</span>;
}

function whyNot({ failed, need_bytes, free_bytes }: BackupFile): Reason {
  switch (failed) {
    case "not_a_backup":
      return { text: "This is not a backup file of Redgres." };
    case "damaged":
      return { text: "The file is not complete, or it was changed. Download it again." };
    case "no_space":
    case "differs":
      return restoreReason(failed, { need_bytes, free_bytes });
    case "newer":
      return { text: "A newer version of Redgres made this file. Update this one first.", way: "updates" };
    case "interrupted":
      return { text: "Checking it was cut off, for example by a restart of the server." };
    default:
      return { text: "The logs say why.", way: "logs" };
  }
}

function Why({ reason: { text, way }, go }: { reason: Reason; go: Go }) {
  return (
    <p className="care-run-step">
      {text}
      <WayButton way={way} go={go} />
    </p>
  );
}

type RefusedProps = {
  title: ReactNode;
  reason: Reason;
  choose: string;
  file: BackupFile | null;
  busy: boolean;
  go: Go;
  onChoose: (opener: HTMLElement) => void;
  onForget: () => void;
};

function Refused({ title, reason, choose, file, busy, go, onChoose, onForget }: RefusedProps) {
  return (
    <Ended kind="failed" title={title}>
      <Why reason={reason} go={go} />
      <Buttons>
        <ChooseButton words={choose} busy={busy} onChoose={onChoose} />
        <ForgetButton file={file} onForget={onForget} />
      </Buttons>
    </Ended>
  );
}

function Buttons({ children }: { children: ReactNode }) {
  return <div className="care-run-step backup-ways">{children}</div>;
}

function ChooseButton({ words, busy, onChoose }: { words: string; busy: boolean; onChoose: (opener: HTMLElement) => void }) {
  return (
    <button type="button" className="link-button" aria-disabled={busy || undefined} onClick={(event) => busy || onChoose(event.currentTarget)}>
      {words}
    </button>
  );
}

/** Less than this is sent again in a moment, so nobody is asked about it. */
const littleBytes = 100 * 1024 * 1024;

/** Without a file on the server there is only the message, which goes away. */
function ForgetButton({ file, onForget }: { file: BackupFile | null; onForget: () => void }) {
  const [asking, setAsking] = useState(false);
  const costly = file !== null && file.received_bytes > littleBytes && !useless.includes(file.failed);
  return (
    <>
      <button type="button" className="link-button" onClick={() => (costly ? setAsking(true) : onForget())}>
        {file ? "Delete what was uploaded" : "Hide this"}
      </button>
      {asking && file ? (
        <Dialog
          title="Delete what was uploaded?"
          intro={
            <>
              The server has {plainSize(file.received_bytes)} of <FileName name={file.name} />. To open it later you would have to upload that again.
            </>
          }
          confirmLabel="Delete"
          danger
          submitting={false}
          onCancel={() => setAsking(false)}
          onConfirm={onForget}
        />
      ) : null}
    </>
  );
}
