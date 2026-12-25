import type { BackupFile } from "../../api/backups";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import RunningPanel from "../server/RunningPanel";
import { plainSize, sizeOf } from "../server/words";
import { Ended, WayButton, type Go } from "./BackupParts";
import { restoreReason, type Reason } from "./backupText";
import type { Sending, Upload } from "./fileSender";
import { isHere } from "./OpenFileDialog";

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
    return (
      <section className="care-run care-run-on" aria-label="What the server does now">
        <p className="care-run-title">
          <Icon name="spinner" size={18} className="spinner" />
          <span>Sending the file</span>
          <span className="care-run-time">{sizeOf(sending.received, sending.size)}</span>
        </p>
        <p className="care-run-step" role="status">
          {sendingSteps[sending.trouble]}
        </p>
        <Buttons>
          <button type="button" className="link-button" onClick={onStop}>
            Stop sending
          </button>
        </Buttons>
      </section>
    );
  }
  if (file === null) {
    return error ? <Refused title="The file was not opened." reason={error} choose="Choose it again" busy={busy} go={go} onChoose={onChoose} onForget={onForget} /> : null;
  }
  if (file.state === "opening") {
    return (
      <RunningPanel title="Checking the file" step="Every part of it is read and compared." startedAt={null} silentSince={silentSince}>
        <p className="care-run-step">You can close this page.</p>
      </RunningPanel>
    );
  }
  if (file.state === "failed" && file.failed !== "wrong_password") {
    return <Refused title="The file was not opened." reason={whyNot(file)} choose={isHere(file) ? "Open it" : "Choose a file"} busy={busy} go={go} onChoose={onChoose} onForget={onForget} />;
  }
  const name = <span className="identifier">{displayText(file.name)}</span>;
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
          <span>{error ? "The file was not sent completely." : here}</span>
        </p>
        {error ? <Why reason={error} go={go} /> : null}
        <p className="care-run-step">
          {error ? <>{here}. </> : null}
          {goesOn} What is here is removed after a day.
        </p>
        <Buttons>
          <ChooseButton words="Choose the file" busy={busy} onChoose={onChoose} />
          <ForgetButton onForget={onForget} />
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
        {name}, {plainSize(file.size_bytes)}. It does not have to be sent again.
      </p>
      <Buttons>
        <ChooseButton words={wrong ? "Type it again" : "Open it"} busy={busy} onChoose={onChoose} />
        <ForgetButton onForget={onForget} />
      </Buttons>
    </section>
  );
}

function whyNot({ failed, need_bytes, free_bytes }: BackupFile): Reason {
  switch (failed) {
    case "not_a_backup":
      return { text: "This is not a backup file of Redgres." };
    case "damaged":
      return { text: "The file is not complete, or it was changed. Download it again." };
    case "no_space":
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
  title: string;
  reason: Reason;
  choose: string;
  busy: boolean;
  go: Go;
  onChoose: (opener: HTMLElement) => void;
  onForget: () => void;
};

function Refused({ title, reason, choose, busy, go, onChoose, onForget }: RefusedProps) {
  return (
    <Ended kind="failed" title={title}>
      <Why reason={reason} go={go} />
      <Buttons>
        <ChooseButton words={choose} busy={busy} onChoose={onChoose} />
        <ForgetButton onForget={onForget} />
      </Buttons>
    </Ended>
  );
}

function Buttons({ children }: { children: React.ReactNode }) {
  return <p className="care-run-step backup-ways">{children}</p>;
}

function ChooseButton({ words, busy, onChoose }: { words: string; busy: boolean; onChoose: (opener: HTMLElement) => void }) {
  return (
    <button type="button" className="link-button" aria-disabled={busy || undefined} onClick={(event) => busy || onChoose(event.currentTarget)}>
      {words}
    </button>
  );
}

function ForgetButton({ onForget }: { onForget: () => void }) {
  return (
    <button type="button" className="link-button" onClick={onForget}>
      Forget the file
    </button>
  );
}
