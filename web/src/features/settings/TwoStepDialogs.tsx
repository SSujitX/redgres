import { useState, type ReactNode, type RefObject } from "react";
import { newRecoveryCodes, startTwoStep, turnTwoStepOff, turnTwoStepOn, type TwoStepStart } from "../../api/auth";
import { errorMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import CopyButton from "../../components/CopyButton";
import Dialog from "../../components/Dialog";
import PasswordField from "../../components/PasswordField";
import { copyRefused, copyText } from "../../text/copyText";
import CodeField, { isWholeCode } from "../auth/CodeField";
import { codeWrong } from "../auth/codeWrong";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import QrPicture from "./QrPicture";

type TwoStepDialogProps = {
  csrf: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
};

const noAnswer = "Redgres did not answer. Look at the page again before you try once more.";
const maybeOn = "Redgres did not answer, so the second step may be on already. Close this and look. If it is on, make new recovery codes.";
const maybeNew = "Redgres did not answer, so the codes that you have may not work any more. Try once more with the next code of your app.";

/** One request of a dialog at a time: what it says when it is refused, and how long to wait. */
function useRequest() {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const lockout = useLockout(() => setError(""));

  /** Returns the answer when the server did it. Without any answer it says `lost`. */
  async function send<T>(request: () => Promise<ApiResult<T & ApiErrorBody>>, lost = noAnswer): Promise<T | null> {
    setError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const { status, body, retryAfter } = await request();
      if (status === 200 || status === 204) {
        return body;
      }
      if (status === 429) {
        lockout.start(retryAfter);
      }
      setError(body.error?.code === "code_wrong" ? codeWrong(body) : errorMessage(body, lost));
    } catch {
      setError(lost);
    } finally {
      setSubmitting(false);
    }
    return null;
  }

  return {
    send,
    /** Takes back what the last answer said. A wait stays. */
    forget() {
      if (!lockout.locked) {
        setError("");
      }
    },
    locked: lockout.locked,
    dialog: {
      submitting,
      error: lockout.locked ? lockoutMessage(error) : error,
      errorWait: lockout.locked ? lockout.text : "",
    },
    voice: (
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    ),
  };
}

/** The password, then the key for the app, then a code that proves the app has it, then the recovery codes. */
export function TurnOnDialog({ csrf, returnFocusRef, onClose }: TwoStepDialogProps) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [start, setStart] = useState<TwoStepStart | null>(null);
  const [codes, setCodes] = useState<string[] | null>(null);
  const request = useRequest();

  if (codes) {
    return <CodesDialog title="The second step is on" codes={codes} returnFocusRef={returnFocusRef} onClose={onClose} />;
  }
  if (!start) {
    return (
      <Dialog
        key="password"
        title="Turn on the second step"
        intro="You need an authenticator app on your phone. Google Authenticator, Microsoft Authenticator, 2FAS, and most password managers can do it."
        confirmLabel="Continue"
        incomplete={password === "" || request.locked}
        {...request.dialog}
        returnFocusRef={returnFocusRef}
        onCancel={onClose}
        onConfirm={async () => {
          const answer = await request.send(() => startTwoStep(csrf, password));
          setPassword("");
          setStart(answer);
        }}
      >
        <PasswordField value={password} submitting={request.dialog.submitting} first onChange={setPassword} />
        {request.voice}
      </Dialog>
    );
  }
  return (
    <Dialog
      key="code"
      title="Add Redgres to your app"
      confirmLabel="Turn on"
      incomplete={!isWholeCode(code) || request.locked}
      {...request.dialog}
      returnFocusRef={returnFocusRef}
      onCancel={onClose}
      onConfirm={async () => {
        const answer = await request.send(() => turnTwoStepOn(csrf, code), maybeOn);
        setCode("");
        setCodes(answer?.recovery_codes ?? null);
      }}
    >
      <AppKey start={start} />
      <CodeField recovery={false} first value={code} submitting={request.dialog.submitting} onChange={setCode} />
      {request.voice}
    </Dialog>
  );
}

/** The key as a picture for the camera, as text, and as a link for the phone itself. */
function AppKey({ start }: { start: TwoStepStart }) {
  const key = start.key ?? "";
  const [copied, setCopied] = useState<"copied" | "failed" | null>(null);
  return (
    <>
      <p>Scan this picture with the app. It then shows a new code every 30 seconds.</p>
      <div className="app-key">
        <QrPicture rows={start.qr ?? []} label="QR code with the key for your app" />
        <div>
          <p className="muted-copy">The camera does not work? Type or paste this key instead.</p>
          <p className="identifier app-key-text">{key.replace(/(.{4})(?=.)/g, "$1 ")}</p>
          <div className="app-key-ways">
            <CopyButton
              label="Copy the key"
              copied={copied === "copied"}
              onClick={() => void copyText(key).then((ok) => setCopied(ok ? "copied" : "failed"))}
            />
            <a className="app-key-link" href={start.address}>
              Open in an app on this device
            </a>
          </div>
          {copied === "failed" ? (
            <p className="field-problem" role="alert">
              {copyRefused} Select the key and copy it yourself.
            </p>
          ) : null}
        </div>
      </div>
    </>
  );
}

/** The recovery codes, which the server cannot show again. */
function CodesDialog({
  title,
  codes,
  returnFocusRef,
  onClose,
}: {
  title: string;
  codes: string[];
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const [kept, setKept] = useState(false);
  const [copied, setCopied] = useState<"copied" | "failed" | null>(null);
  const text = codes.join("\n");

  function save() {
    const about = `Recovery codes of Redgres on ${window.location.host}\nEach one signs you in once, after your password, when your phone is gone.\n\n`;
    const address = URL.createObjectURL(new Blob([`${about}${text}\n`], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = address;
    link.download = "redgres-recovery-codes.txt";
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(address), 1000);
    setKept(true);
  }

  return (
    <Dialog
      title={title}
      intro="Keep these ten recovery codes where you find them without your phone. When the phone is gone, each one signs you in once, in place of the code of the app. Redgres cannot show them again."
      cancelLabel="Done"
      submitting={false}
      unsaved={kept ? "" : "These codes are shown only once. Without them and without your phone, only root on the server lets you in."}
      unsavedAnswers={{ stay: "Back to the codes", leave: "Close" }}
      returnFocusRef={returnFocusRef}
      onCancel={onClose}
    >
      <ul className="recovery-codes identifier">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="app-key-ways recovery-ways">
        <CopyButton
          label="Copy all codes"
          action="Copy all"
          copied={copied === "copied"}
          onClick={() =>
            void copyText(text).then((ok) => {
              setCopied(ok ? "copied" : "failed");
              setKept((was) => was || ok);
            })
          }
        />
        <button type="button" className="text-button" onClick={save}>
          Save as a file
        </button>
      </div>
      <p className={copied === "failed" ? "field-problem" : "visually-hidden"} role={copied === "failed" ? "alert" : "status"}>
        {copied === "failed" ? `${copyRefused} Save them as a file, or write them down.` : copied === "copied" ? "Codes copied." : ""}
      </p>
    </Dialog>
  );
}

/** What a change of the second step takes. Somebody at an open console has neither. */
function ChangeDialog({
  title,
  intro,
  confirmLabel,
  returnFocusRef,
  onSend,
  onClose,
}: {
  title: string;
  intro: ReactNode;
  confirmLabel: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onSend: (request: ReturnType<typeof useRequest>, password: string, code: string) => Promise<boolean>;
  onClose: () => void;
}) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const request = useRequest();
  return (
    <Dialog
      title={title}
      intro={intro}
      confirmLabel={confirmLabel}
      incomplete={password === "" || !isWholeCode(code) || request.locked}
      {...request.dialog}
      returnFocusRef={returnFocusRef}
      onCancel={onClose}
      onConfirm={async () => {
        if (!(await onSend(request, password, code))) {
          setPassword("");
          setCode("");
        }
      }}
    >
      <CodeField first value={code} submitting={request.dialog.submitting} onChange={setCode} onSwitch={request.forget} />
      <PasswordField value={password} submitting={request.dialog.submitting} onChange={setPassword} />
      {request.voice}
    </Dialog>
  );
}

export function TurnOffDialog({ csrf, returnFocusRef, onClose }: TwoStepDialogProps) {
  return (
    <ChangeDialog
      title="Turn off the second step"
      intro="Your password alone then opens this console again. The recovery codes stop working, and the entry in your app is of no more use."
      confirmLabel="Turn off"
      returnFocusRef={returnFocusRef}
      onSend={async (request, password, code) => {
        const done = (await request.send(() => turnTwoStepOff(csrf, password, code))) !== null;
        if (done) {
          onClose();
        }
        return done;
      }}
      onClose={onClose}
    />
  );
}

export function NewCodesDialog({ csrf, returnFocusRef, onClose }: TwoStepDialogProps) {
  const [codes, setCodes] = useState<string[] | null>(null);
  if (codes) {
    return <CodesDialog title="Your new recovery codes" codes={codes} returnFocusRef={returnFocusRef} onClose={onClose} />;
  }
  return (
    <ChangeDialog
      title="New recovery codes"
      intro="You get ten new ones. The ones you have now stop working."
      confirmLabel="Make new codes"
      returnFocusRef={returnFocusRef}
      onSend={async (request, password, code) => {
        const answer = await request.send(() => newRecoveryCodes(csrf, password, code), maybeNew);
        setCodes(answer?.recovery_codes ?? null);
        return answer !== null;
      }}
      onClose={onClose}
    />
  );
}
