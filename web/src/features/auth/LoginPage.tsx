import { FormEvent, useEffect, useId, useRef, useState } from "react";
import { errorMessage, login } from "../../api/auth";
import LockoutText from "./LockoutText";
import { useLockout } from "./useLockout";
import CopyCommand from "../../components/CopyCommand";
import BrandLogo, { RedgresMark } from "../../components/BrandLogo";
import Icon, { EngineMark } from "../../components/icons";
import ThemeToggle from "../../components/ThemeToggle";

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
  const errorId = useId();
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    document.title = "Sign in — Redgres";
    // The page before it may have been scrolled.
    window.scrollTo(0, 0);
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

  const describedBy = error || lockout.text ? errorId : undefined;

  return (
    <div className="login-page">
      <main className="login-main">
        <header className="login-header">
          <a className="brand-logo-login-link" href="/" aria-label="Redgres home">
            <BrandLogo className="brand-logo-login" />
          </a>
          <ThemeToggle />
        </header>
        <section className="login-panel" aria-labelledby="login-heading">
          <h1 className="visually-hidden">Redgres</h1>
          <h2 id="login-heading" className="login-panel-heading">
            Sign in
          </h2>
          <p className="muted-copy">PostgreSQL and Redis on your own server, from one console.</p>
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
                value={username}
                onChange={(event) => setUsername(event.target.value)}
                required
                aria-invalid={error && !lockout.locked ? true : undefined}
                aria-describedby={describedBy}
              />
            </div>
            <div className="login-field">
              <label htmlFor="password">Password</label>
              <div className="password-row">
                <input
                  ref={passwordRef}
                  id="password"
                  name="password"
                  type={showPassword ? "text" : "password"}
                  autoComplete="current-password"
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  required
                  aria-invalid={error && !lockout.locked ? true : undefined}
                  aria-describedby={describedBy}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={showPassword ? "Hide password" : "Show password"}
                  aria-pressed={showPassword}
                  title={showPassword ? "Hide password" : "Show password"}
                  onClick={() => setShowPassword((value) => !value)}
                >
                  <Icon name={showPassword ? "eye-off" : "eye"} />
                </button>
              </div>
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
        </section>
      </main>
      <LoginArt />
    </div>
  );
}

/** The Redgres mark drawn large: one hub, wired to the two engines it looks after. */
function LoginArt() {
  return (
    <aside className="login-art" aria-hidden="true">
      <div className="login-art-map">
        <svg viewBox="0 0 520 440" className="login-art-lines">
          <path pathLength={1} d="M150 220C250 220 230 92 346 92" />
          <path pathLength={1} d="M150 220C250 220 230 348 346 348" />
        </svg>
        <span className="login-art-hub">
          <RedgresMark size={72} />
        </span>
        <span className="login-art-node login-art-postgres">
          <EngineMark service="postgres" size={44} />
          <span>PostgreSQL</span>
        </span>
        <span className="login-art-node login-art-redis">
          <EngineMark service="redis" size={40} />
          <span>Redis</span>
        </span>
      </div>
    </aside>
  );
}
