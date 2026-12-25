import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import type { SetupFile } from "../../api/setupFile";
import CopyCommand from "../../components/CopyCommand";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import { isPrivateConnection } from "../../connection";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { Names } from "../backups/BackupParts";
import { everythingStep } from "../backups/backupText";
import type { Sending } from "../backups/fileSender";
import { Step, type StepState } from "../domain/DomainParts";
import { plainSize, sizeOf } from "../server/words";
import AuthFrame from "./AuthFrame";
import { makeSetupLink, restoreEverything } from "./commands";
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
      <AuthFrame heading="Restore your server" headingRef={headingRef} sentence={missingTexts[missing]}>
        {back}
      </AuthFrame>
    );
  }
  return (
    <AuthFrame heading="Restore your server" headingRef={headingRef} sentence="Bring everything from another server to this one.">
      <div ref={stepsRef} className="restore-steps">
        <Step number={1} title="Choose your file" heading="h3" state={stateOf(1)}>
          {stage === "over" ? <Over onAsk={upload.ask} /> : <ChooseFile upload={upload} locked={locked} />}
        </Step>
        <Step number={2} title="Type its password on the server" heading="h3" state={stateOf(2)}>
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
              <span className="identifier">{displayText(here.name)}</span>. The other file takes its place.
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
          <p>Sending {name}</p>
          <Bar label="Sent" value={sending.received} of={sending.size} text={sizeOf(sending.received, sending.size)} />
          {/* The size changes all the time, so only what follows is read out. */}
          <p className="restore-count">
            {sizeOf(sending.received, sending.size)}. <span role="status">{sendingWords[sending.trouble]}</span>
          </p>
        </>
      ) : here && arrived > 0 ? (
        <p>
          {sizeOf(arrived, here.size)} of {name} are here. Choose the same file again, and it goes on where it stopped.
        </p>
      ) : (
        <p>The file you downloaded under Backups. It stays locked on its way.</p>
      )}
      {problem && !locked ? (
        <p id={errorId} className="form-error" role="alert">
          {problem}
        </p>
      ) : null}
      {locked ? null : (
        <>
          <input
            ref={inputRef}
            type="file"
            hidden
            aria-label="Backup file"
            onChange={(event) => {
              const file = event.target.files?.[0];
              // The same file can be chosen again.
              event.target.value = "";
              if (file) {
                choose(file);
              }
            }}
          />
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
          {stage === "asking" ? (
            <Late key={offering}>
              <Doing>{offering ? "Asking the server whether it can take the file." : "Asking the server what is here."}</Doing>
            </Late>
          ) : null}
        </>
      )}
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

function Bar({ label, value, of, text }: { label: string; value: number; of: number; text: string }) {
  const percent = of > 0 ? Math.min(100, (value / of) * 100) : 0;
  return (
    <span className="share-bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.floor(percent)} aria-valuetext={text}>
      <span style={{ width: `${percent}%` }} />
    </span>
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
        {counts ? <Bar label="Restored" value={done} of={total} text={`${done} of ${countOf(total, "database")}`} /> : null}
        <p>You can close this page.</p>
      </>
    );
  }
  return (
    <>
      <p>
        Run this in the window where you installed Redgres. If it still waits for your account, press Ctrl+C there first.
        The command asks for the password{isPrivateConnection() ? "" : ", because this page is not encrypted"}.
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

function SignIn({ server: { databases, account } }: { server: SetupFile }) {
  const missing = databases.filter(({ failed }) => failed !== "").map(({ name }) => name);
  return (
    <>
      <p role="status">
        {missing.length === 0 ? (
          "Everything is back."
        ) : (
          <>
            {databases.length - missing.length} of {countOf(databases.length, "database")} are back, without <Names values={missing} />. Overview says why.
          </>
        )}{" "}
        {account
          ? "Use the name and password of your old server."
          : "The account of your old server did not come along. This command makes a link for a new one."}
      </p>
      {account ? (
        <>
          <a className="primary-button" href="/">
            Sign in
          </a>
          {isPrivateConnection() ? null : <p>This address is not encrypted. Change your password once your domain works.</p>}
        </>
      ) : (
        <CopyCommand text={makeSetupLink} label="Copy the command for the server" />
      )}
    </>
  );
}
