import type { BackupFile } from "../../api/backups";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import RunningPanel from "../server/RunningPanel";
import { plainSize, sizeOf } from "../server/words";
import { Ended } from "./BackupParts";
import { roomText } from "./backupText";
import type { Upload } from "./fileSender";

type FilePanelProps = {
  /** What this window sends right now. */
  upload: Upload;
  /** What the server has of a file. */
  file: BackupFile | null;
  silentSince: number;
  busy: boolean;
  onChoose: (opener: HTMLElement) => void;
  onForget: () => void;
};

/** A backup file on its way in: being sent, waiting for its password, being checked, or refused. */
export default function FilePanel({ upload: { sending, error }, file, silentSince, busy, onChoose, onForget }: FilePanelProps) {
  if (sending) {
    return (
      <section className="care-run care-run-on" aria-label="What the server does now">
        <p className="care-run-title">
          <Icon name="spinner" size={18} className="spinner" />
          <span>Sending the file</span>
          {/* Moves with every piece, so it is for the eyes only. */}
          <span className="care-run-time" aria-hidden="true">
            {sizeOf(sending.received, sending.size)}
          </span>
        </p>
        <p className="care-run-step" role="status">
          {sending.lost
            ? "The connection was lost. This goes on by itself when it is back."
            : "Keep this window open until all of it is there. You can look at other pages meanwhile."}
        </p>
        <Buttons>
          <button type="button" className="link-button" onClick={onForget}>
            Stop sending
          </button>
        </Buttons>
      </section>
    );
  }
  if (file === null) {
    return error ? <Refused title="The file was not opened." text={error} choose="Choose it again" busy={busy} onChoose={onChoose} /> : null;
  }
  if (file.state === "opening") {
    return (
      <RunningPanel title="Checking the file" step="Every part of it is read and compared." startedAt={null} silentSince={silentSince}>
        <p className="care-run-step">You can close this page.</p>
      </RunningPanel>
    );
  }
  if (file.state === "failed" && file.failed !== "wrong_password") {
    return <Refused title="The file was not opened." text={whyNot(file)} choose="Choose a file" busy={busy} onChoose={onChoose} onForget={onForget} />;
  }
  const name = <span className="identifier">{displayText(file.name)}</span>;
  if (file.state === "sending") {
    return (
      <section className="care-run" aria-label="A file that is not complete">
        <p className="care-run-title">
          <Icon name="info" size={18} />
          <span>
            {sizeOf(file.received_bytes, file.size_bytes)} of {name} are here
          </span>
        </p>
        <p className="care-run-step">{error || "Choose the same file again. It goes on where it stopped."}</p>
        <Buttons>
          <ChooseButton words="Choose the file" busy={busy} onChoose={onChoose} />
          <ForgetButton onForget={onForget} />
        </Buttons>
      </section>
    );
  }
  const wrong = file.failed === "wrong_password" ? "This password does not open the file." : error;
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

function whyNot({ failed, need_bytes, free_bytes }: BackupFile): string {
  switch (failed) {
    case "not_a_backup":
      return "This is not a backup file of Redgres.";
    case "damaged":
      return "The file is not complete, or it was changed. Download it again.";
    case "no_space":
      return `There is not enough room${need_bytes > 0 ? `: ${roomText(need_bytes, free_bytes)}` : "."}`;
    case "newer":
      return "A newer version of Redgres made this file. Update this one first.";
    case "interrupted":
      return "Checking it was cut off, for example by a restart of the server.";
    default:
      return "The logs say why.";
  }
}

type RefusedProps = {
  title: string;
  text: string;
  choose: string;
  busy: boolean;
  onChoose: (opener: HTMLElement) => void;
  onForget?: () => void;
};

function Refused({ title, text, choose, busy, onChoose, onForget }: RefusedProps) {
  return (
    <Ended kind="failed" title={title}>
      <p className="care-run-step">{text}</p>
      <Buttons>
        <ChooseButton words={choose} busy={busy} onChoose={onChoose} />
        {onForget ? <ForgetButton onForget={onForget} /> : null}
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
