import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { SetupFile } from "../../api/setupFile";
import CopyCommand from "../../components/CopyCommand";
import Dialog from "../../components/Dialog";
import FileInput from "../../components/FileInput";
import Icon from "../../components/icons";
import ProgressBar from "../../components/ProgressBar";
import { isPrivateConnection } from "../../connection";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { Name } from "../backups/BackupParts";
import { canStillCome, everythingStep, whyAway, whyPart } from "../backups/backupText";
import type { Sending } from "../backups/fileSender";
import { Step, type StepState } from "../domain/DomainParts";
import { plainSize, sizeOf } from "../server/words";
import AuthFrame from "./AuthFrame";
import { fetchCopy, makeSetupLink, newOwnerPassword, restoreEverything } from "./commands";
import type { SetupUpload } from "./useSetupFile";

type RestoreServerProps = {
  upload: SetupUpload;
  /** Back to the form for a new account. */
  onBack: () => void;
};

const missingTexts = {
  app_only: "This server has only the application of Redgres. Its databases are elsewhere, so restore them there.",
  off: "Backups are not set up on this server, so it cannot open a backup file.",
};

/** Brings everything of another server to this new one: the file from here, its password on the server. */
export default function RestoreServer({ upload, onBack }: RestoreServerProps) {
  const { stage, here, arrived, sending, server, missing, other } = upload;
  const [leaving, setLeaving] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const stepsRef = useRef<HTMLDivElement>(null);
  const state = stage === "following" ? (server?.state ?? "complete") : stage;

  useEffect(() => headingRef.current?.focus(), []);

  // What had the focus went away with its step. The one that is next is read from its beginning.
  useEffect(() => {
    if (document.activeElement === document.body) {
      const step = stepsRef.current?.querySelector<HTMLElement>(".step-current");
      step?.setAttribute("tabindex", "-1");
      step?.focus({ preventScroll: true });
    }
  }, [state]);

  const at = state === "done" ? 3 : stage === "following" ? 2 : 1;
  const stateOf = (step: number): StepState => (step < at ? "done" : step === at ? "current" : "todo");
  /** Root decides from here on, until it is over. */
  const locked = state === "restoring" || state === "done";
  const waits = sending !== null || (arrived > 0 && stage !== "over");
  const part = sending !== null || (here !== null && arrived < here.size);
  const back = (
    <button type="button" className="link-button restore-back" onClick={() => (waits ? setLeaving(true) : onBack())}>
      Create a new account instead
    </button>
  );

  if (missing) {
    return (
      <AuthFrame steady heading="Restore your server" headingRef={headingRef} sentence={missingTexts[missing]}>
        {back}
      </AuthFrame>
    );
  }
  return (
    <AuthFrame steady heading="Restore your server" headingRef={headingRef} sentence="Bring everything from another server to this one.">
      <div ref={stepsRef} className="restore-steps">
        <Step number={1} title="Upload your backup" heading="h3" state={stateOf(1)}>
          {stage === "over" ? <Over onAsk={upload.ask} /> : <ChooseFile upload={upload} locked={locked} />}
        </Step>
        <Step number={2} title="Restore it on the server" heading="h3" state={stateOf(2)}>
          {at === 2 ? <OnTheServer server={server} silentFor={upload.silentFor} /> : null}
        </Step>
        <Step number={3} title="Sign in" heading="h3" state={stateOf(3)}>
          {at === 3 && server ? <SignIn server={server} /> : null}
        </Step>
      </div>
      {locked ? null : back}
      {leaving ? (
        <Dialog
          title="Create a new account instead?"
          intro={
            part
              ? "What has arrived of the file stays on the server for a day. Come back here to send the rest, as long as there is no account."
              : "The file stays on the server for a day. Come back here to go on with it, as long as there is no account."
          }
          confirmLabel="Create a new account"
          submitting={false}
          onCancel={() => setLeaving(false)}
          onConfirm={() => {
            upload.pause();
            onBack();
          }}
        />
      ) : null}
      {other && here ? (
        <Dialog
          title="Send the other file?"
          intro={
            <>
              The server has {part ? "a part of " : ""}
              <span className="identifier">{displayText(here.name)}</span>.{" "}
              {other.name === here.name ? "This one has the same name, but it is another file. It" : "The other file"} takes its place.
            </>
          }
          confirmLabel="Send the other file"
          submitting={false}
          onCancel={upload.keepFile}
          onConfirm={upload.takeOther}
        />
      ) : null}
    </AuthFrame>
  );
}

const sendingWords: Record<Sending["trouble"], string> = {
  "": "Keep this page open.",
  lost: "The connection was lost. This goes on by itself when it is back.",
  refused: "The server cannot take the file right now. This page keeps trying.",
};

/** `locked`: root has begun with the file, so nothing about it can be chosen any more. */
function ChooseFile({ upload: { stage, here, arrived, sending, problem, offering, choose }, locked }: { upload: SetupUpload; locked: boolean }) {
  const errorId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const complete = stage === "following";
  const nothingYet = !offering && !(complete && here) && !sending && !(here && arrived > 0);
  const name = <span className="identifier">{displayText(offering || (here?.name ?? ""))}</span>;
  return (
    <>
      {offering ? (
        <p>{name}</p>
      ) : complete && here ? (
        <p>
          {name}, {plainSize(here.size)}
        </p>
      ) : sending ? (
        <>
          <p>Uploading {name}</p>
          <ProgressBar label="Uploaded" value={sending.received} of={sending.size} text={sizeOf(sending.received, sending.size)} />
          {/* The size changes all the time, so only what follows is read out. */}
          <p>
            {sizeOf(sending.received, sending.size)}. <span role="status">{sendingWords[sending.trouble]}</span>
          </p>
        </>
      ) : here && arrived > 0 ? (
        <p>
          {sizeOf(arrived, here.size)} of {name} are here. Choose the same file again, and it goes on where it stopped.
        </p>
      ) : (
        <p>The file you downloaded under Backup and restore, or a copy that Redgres sent to another place. It stays locked on its way.</p>
      )}
      {problem && !locked ? (
        <p id={errorId} className="form-error" role="alert">
          {problem}
        </p>
      ) : null}
      {locked ? null : stage === "asking" && !offering ? (
        // No button before it is known that this server can take a file. Its place is kept.
        <div className="restore-asking">
          <Late>
            <Doing>Asking the server what is here.</Doing>
          </Late>
        </div>
      ) : (
        <>
          <FileInput ref={inputRef} label="Backup file" onFile={choose} />
          {complete || sending || offering ? (
            <button key="other" type="button" className="link-button" onClick={() => inputRef.current?.click()}>
              Choose another file
            </button>
          ) : (
            <button
              key="first"
              type="button"
              className="primary-button"
              aria-describedby={problem ? errorId : undefined}
              onClick={() => inputRef.current?.click()}
            >
              Choose file
            </button>
          )}
          {offering ? (
            <Late key={offering}>
              <Doing>Asking the server whether it can take the file.</Doing>
            </Late>
          ) : null}
        </>
      )}
      {nothingYet && !locked ? (
        <>
          <p>
            The server can also load such a copy itself. Run this in the window where you installed Redgres. If it still waits for your account, press Ctrl+C
            there first. The command asks for the place and says how to go on.
          </p>
          <CopyCommand text={fetchCopy} label="Copy the command that loads a copy" />
        </>
      ) : null}
    </>
  );
}

/** An answer that comes at once is not announced, because that would only flicker. */
function Late({ children }: { children: ReactNode }) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), 500);
    return () => window.clearTimeout(timer);
  }, []);
  return shown ? children : null;
}

/** The key of the file is good no more. */
function Over({ onAsk }: { onAsk: () => void }) {
  return (
    <>
      <p role="alert">The file goes on in another window, or it is older than a day.</p>
      <button type="button" className="primary-button" onClick={onAsk}>
        Go on in this window
      </button>
    </>
  );
}

/** A service that starts again is away for some seconds, which is not worth a word. */
const patience = 6_000;
const longSilence = 300_000;

function OnTheServer({ server, silentFor }: { server: SetupFile | null; silentFor: number }) {
  const state = server?.state ?? "complete";
  if (state === "failed") {
    return (
      <>
        <p className="form-error" role="alert">
          The restore stopped. The window on the server says why.
        </p>
        <p>This command starts it once more, from the same file.</p>
        <CopyCommand text={restoreEverything} label="Copy the command for the server" />
      </>
    );
  }
  if (server && state === "restoring") {
    const { step, done, total } = server;
    const counts = step === "databases" && total > 0;
    return (
      <>
        <Doing>{silentFor < patience ? everythingStep(server) : silentWords(silentFor, true)}</Doing>
        {counts ? <ProgressBar label="Restored" value={done} of={total} text={`${done} of ${countOf(total, "database")}`} /> : null}
        <p>You can close this page.</p>
      </>
    );
  }
  return (
    <>
      <p>
        Run this in the window where you installed Redgres. If it still waits for your account, press Ctrl+C there first. The command asks for the password
        {isPrivateConnection() ? "" : ", because this page is not encrypted"}.
      </p>
      <CopyCommand text={restoreEverything} label="Copy the command for the server" />
      <Doing>{silentFor < patience ? "Waiting for the password." : silentWords(silentFor, false)}</Doing>
    </>
  );
}

function Doing({ children }: { children: ReactNode }) {
  return (
    <p className="restore-doing" role="status">
      <Icon name="spinner" size={16} className="spinner" />
      <span>{children}</span>
    </p>
  );
}

function silentWords(ms: number, restoring: boolean): string {
  if (ms >= longSilence) {
    return "The server has not answered for some minutes. This page keeps asking, and the window on the server shows how far it is.";
  }
  return `The server does not answer right now. ${restoring ? "It starts again during a restore, so this" : "This"} page keeps asking.`;
}

function SignIn({ server: { databases, parts, left_count: left, account } }: { server: SetupFile }) {
  const missing = databases.filter(({ failed }) => failed !== "");
  /** The account of the old server is here, and no other one. */
  const came = account && !parts.some(({ name }) => name === "account");
  const [all, areBack] = came && parts.length === 0 && left === 0 ? ["Everything", "is back."] : ["All databases", "are back."];
  return (
    <>
      <p role="status">
        {missing.length === 0
          ? `${all} ${areBack}`
          : missing.every(({ failed }) => failed === "outside")
            ? `${all} in the file ${areBack}`
            : `${databases.length - missing.length} of ${countOf(databases.length, "database")} are back.`}
        {came ? " Use the name and password of your old server." : ""}
      </p>
      {missing.length > 0 ? (
        <ul className="restore-away">
          {missing.map((one) => (
            <li key={one.name}>
              <Name value={one.name} />. {whyAway(one).text}
            </li>
          ))}
        </ul>
      ) : null}
      {missing.some(canStillCome) ? <p>Overview shows how to add what can still come back.</p> : null}
      {left > 0 ? <p>{left === 1 ? "One thing" : countOf(left, "thing")} did not come back. Overview says which, and why.</p> : null}
      {parts.map((part) => (
        <p key={part.name}>{whyPart(part).text}</p>
      ))}
      {account ? (
        <>
          {came ? null : <p>Use the account of this server.</p>}
          <a className="primary-button" href="/">
            Sign in
          </a>
          {isPrivateConnection() ? null : <p>This address is not encrypted. Change your password once your domain works.</p>}
          {came ? null : (
            <>
              <p>If you do not have its password, this command makes a new one.</p>
              <CopyCommand text={newOwnerPassword} label="Copy the command for the server" />
            </>
          )}
        </>
      ) : (
        <>
          <p>This command makes a link for a new account.</p>
          <CopyCommand text={makeSetupLink} label="Copy the command for the server" />
        </>
      )}
    </>
  );
}
