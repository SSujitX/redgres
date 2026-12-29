import { FormEvent, useEffect, useId, useRef, useState } from "react";
import { errorMessage, login } from "../../api/auth";
import LockoutText from "./LockoutText";
import { useLockout } from "./useLockout";
import CopyCommand from "../../components/CopyCommand";
import AuthFrame from "./AuthFrame";
import CodePage from "./CodePage";
import PasswordInput from "./PasswordInput";

type LoginPageProps = {
  onSuccess: (username: string, csrf: string) => void;
  notice?: string;
  /** For the server, and named in the notice. It stays until the owner is signed in. */
  command?: string;
};

export default function LoginPage({ onSuccess, notice, command }: LoginPageProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState("");
  const lockout = useLockout(() => setError(""));
  const [submitting, setSubmitting] = useState(false);
  /** The password was right, and the server wants a code too. */
  const [codeAsked, setCodeAsked] = useState(false);
  const errorId = useId();
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    usernameRef.current?.focus();
    return () => {
      setPassword("");
    };
  }, []);
  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting) {
      return;
    }
    setError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const result = await login(username, password);
      if (result.status === 200 && result.body.owner?.username && result.body.csrf_token) {
        setPassword("");
        onSuccess(result.body.owner.username, result.body.csrf_token);
        return;
      }
      if (result.status === 200 && result.body.step === "code") {
        setPassword("");
        setShowPassword(false);
        setCodeAsked(true);
        return;
      }
      setError(errorMessage(result.body, "Invalid username or password."));
      if (result.status === 429) {
        lockout.start(result.retryAfter);
      }
    } catch {
      setError("Redgres did not answer, so you are not signed in.");
    } finally {
      setSubmitting(false);
    }
    // Every way to get here is an attempt that failed: the next one starts with the password.
    passwordRef.current?.select();
    passwordRef.current?.focus();
  }

  // The browser can fill the password in again, so the next attempt starts there.
  useEffect(() => {
    if (!codeAsked && username !== "") {
      passwordRef.current?.focus();
    }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- only the way back from the code, and not every letter of the name
  }, [codeAsked]);

  if (codeAsked) {
    return (
      <CodePage
        onSuccess={onSuccess}
        onStartAgain={(why) => {
          setCodeAsked(false);
          setError(why);
        }}
      />
    );
  }

  const describedBy = error || lockout.text ? errorId : undefined;

  return (
    <AuthFrame heading="Sign in" sentence="PostgreSQL and Redis on your own server, from one console.">
      <form className="login-form" onSubmit={handleSubmit} aria-busy={submitting}>
        {notice && (command || !error) ? (
          <p className="form-warning" role="alert">
            {notice}
          </p>
        ) : null}
        {command ? <CopyCommand text={command} label="Copy the command for the server" /> : null}
        <LockoutText id={errorId} message={error} lockout={lockout} />
        <div className="login-field">
          <label htmlFor="username">Username</label>
          <input
            ref={usernameRef}
            id="username"
            name="username"
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoCorrect="off"
            value={username}
            onChange={(event) => setUsername(event.target.value)}
            required
            aria-invalid={error && !lockout.locked ? true : undefined}
            aria-describedby={describedBy}
          />
        </div>
        <div className="login-field">
          <label htmlFor="password">Password</label>
          <PasswordInput
            ref={passwordRef}
            id="password"
            name="password"
            shown={showPassword}
            onShownChange={setShowPassword}
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            required
            aria-invalid={error && !lockout.locked ? true : undefined}
            aria-describedby={describedBy}
          />
        </div>
        <button
          type="submit"
          className="primary-button"
          disabled={lockout.locked}
          aria-disabled={submitting || undefined}
        >
          Sign in
        </button>
      </form>
    </AuthFrame>
  );
}
