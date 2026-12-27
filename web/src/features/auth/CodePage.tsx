import { FormEvent, useEffect, useId, useRef, useState } from "react";
import { errorMessage, loginWithCode } from "../../api/auth";
import AuthFrame from "./AuthFrame";
import CodeField, { isWholeCode } from "./CodeField";
import { codeWrong } from "./codeWrong";
import LockoutText from "./LockoutText";
import { useLockout } from "./useLockout";

type CodePageProps = {
  onSuccess: (username: string, csrf: string) => void;
  /** Back to the password, with the reason when it was not the owner who wanted that. */
  onStartAgain: (why: string) => void;
};

/** The second step of the sign-in. The password was right. */
export default function CodePage({ onSuccess, onStartAgain }: CodePageProps) {
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const lockout = useLockout(() => setError(""));
  const errorId = useId();
  const fieldRef = useRef<HTMLInputElement>(null);

  useEffect(() => fieldRef.current?.focus(), []);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting || !isWholeCode(code)) {
      return;
    }
    setError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const result = await loginWithCode(code);
      if (result.status === 200 && result.body.owner?.username && result.body.csrf_token) {
        onSuccess(result.body.owner.username, result.body.csrf_token);
        return;
      }
      const why = result.body.error?.code;
      if (why === "sign_in_expired") {
        onStartAgain(errorMessage(result.body, "Enter your user name and password again."));
        return;
      }
      if (result.status === 429) {
        lockout.start(result.retryAfter);
      }
      setError(why === "code_wrong" ? codeWrong(result.body) : errorMessage(result.body, "Redgres did not answer, so you are not signed in."));
    } catch {
      setError("Redgres did not answer, so you are not signed in.");
    } finally {
      setSubmitting(false);
    }
    setCode("");
    fieldRef.current?.focus();
  }

  return (
    <AuthFrame heading="Enter your code" sentence="Your account has a second step: a code from the app on your phone.">
      <form className="login-form" onSubmit={handleSubmit} aria-busy={submitting}>
        <LockoutText id={errorId} message={error} lockout={lockout} />
        <CodeField
          ref={fieldRef}
          value={code}
          onChange={setCode}
          onSwitch={() => {
            if (!lockout.locked) {
              setError("");
            }
          }}
          submitting={submitting}
          aria-invalid={error && !lockout.locked ? true : undefined}
          aria-describedby={error || lockout.text ? errorId : undefined}
        />
        <button
          type="submit"
          className="primary-button"
          disabled={lockout.locked || !isWholeCode(code)}
          aria-disabled={submitting || undefined}
        >
          Sign in
        </button>
        <button type="button" className="text-button" onClick={() => onStartAgain("")}>
          Start again
        </button>
      </form>
    </AuthFrame>
  );
}
