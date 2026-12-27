import { useEffect, useRef, useState } from "react";
import { confirmPassword } from "../../api/auth";
import { errorMessage, setAskPassword } from "../../api/client";
import Dialog from "../../components/Dialog";
import PasswordField from "../../components/PasswordField";
import { lockoutMessage } from "./LockoutText";
import { useLockout } from "./useLockout";

const noAnswer = "Redgres did not answer. Try it once more.";

/**
 * Asks for the owner password when the server wants it again before it shows a saved one. The console has it once:
 * whatever request was refused goes on by itself after the password.
 */
export default function PasswordQuestion({ csrf }: { csrf: string }) {
  const [asked, setAsked] = useState(false);
  const waiting = useRef<((answer: boolean) => void)[]>([]);

  function answer(typed: boolean) {
    const all = waiting.current;
    waiting.current = [];
    setAsked(false);
    all.forEach((tell) => tell(typed));
  }

  useEffect(() => {
    const stop = setAskPassword(
      (signal) =>
        new Promise((resolve) => {
          // Two requests at once are one question. It goes when nobody waits for the answer any more.
          waiting.current.push(resolve);
          setAsked(true);
          signal?.addEventListener(
            "abort",
            () => {
              waiting.current = waiting.current.filter((tell) => tell !== resolve);
              setAsked(waiting.current.length > 0);
              resolve(false);
            },
            { once: true },
          );
        }),
    );
    return () => {
      stop();
      answer(false);
    };
  }, []);

  return asked ? <Question csrf={csrf} onAnswer={answer} /> : null;
}

function Question({ csrf, onAnswer }: { csrf: string; onAnswer: (typed: boolean) => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const lockout = useLockout(() => setError(""));

  async function send() {
    setError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const result = await confirmPassword(csrf, password);
      if (result.status === 204) {
        onAnswer(true);
        return;
      }
      if (result.status === 429) {
        lockout.start(result.retryAfter);
      }
      setPassword("");
      setError(errorMessage(result.body, noAnswer));
    } catch {
      setError(noAnswer);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog
      question
      title="Type your password again"
      intro="You typed it last more than 30 minutes ago. Redgres asks before it shows a saved password, in case somebody else sits at your computer."
      confirmLabel="Continue"
      incomplete={password === "" || lockout.locked}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      onCancel={() => onAnswer(false)}
      onConfirm={() => void send()}
    >
      <PasswordField value={password} submitting={submitting} first onChange={setPassword} />
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}
