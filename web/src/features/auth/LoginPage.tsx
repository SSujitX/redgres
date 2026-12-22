import { FormEvent, useEffect, useId, useState } from "react";
import { errorMessage, login } from "../../api/auth";
import BrandLogo from "../../components/BrandLogo";
import Icon, { EngineMark } from "../../components/icons";
import ThemeToggle from "../../components/ThemeToggle";

type LoginPageProps = {
  onSuccess: (username: string, csrf: string) => void;
  notice?: string;
};

export default function LoginPage({ onSuccess, notice }: LoginPageProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState("");
  const [retryAfter, setRetryAfter] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const errorId = useId();
  const retryId = useId();

  useEffect(() => {
    document.title = "Sign in — Redgres";
    return () => {
      setPassword("");
    };
  }, []);
  // The button is disabled during a lockout, so nothing else could re-enable it.
  useEffect(() => {
    const seconds = formatRetryAfter(retryAfter)?.seconds;
    if (!seconds) {
      return;
    }
    const timer = window.setTimeout(() => setRetryAfter(null), Math.min(seconds * 1000, 2_147_483_647));
    return () => window.clearTimeout(timer);
  }, [retryAfter]);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setError("");
    setRetryAfter(null);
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
        setRetryAfter(result.retryAfter);
      }
    } catch {
      setError("Sign-in is unavailable. Try again.");
    } finally {
      setSubmitting(false);
    }
  }

  const retry = formatRetryAfter(retryAfter);
  const describedBy = [error ? errorId : null, retry ? retryId : null].filter(Boolean).join(" ") || undefined;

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
            {notice && !error ? (
              <p className="form-warning" role="alert">
                {notice}
              </p>
            ) : null}
            {error ? (
              <p id={errorId} className="form-error" role="alert">
                {error}
              </p>
            ) : null}
            {retry ? (
              <p id={retryId} className="form-warning" role="status">
                {retry.text}
              </p>
            ) : null}
            <div className="login-field">
              <label htmlFor="username">Username</label>
              <input
                id="username"
                name="username"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                value={username}
                onChange={(event) => setUsername(event.target.value)}
                required
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy}
              />
            </div>
            <div className="login-field">
              <label htmlFor="password">Password</label>
              <div className="password-row">
                <input
                  id="password"
                  name="password"
                  type={showPassword ? "text" : "password"}
                  autoComplete="current-password"
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  required
                  aria-invalid={error ? true : undefined}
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
            <button type="submit" className="primary-button" disabled={submitting || Boolean(retry?.disable)}>
              Log in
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
          <img src="/assets/redgres-favicon-light.png" alt="" width={72} height={72} />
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

export function formatRetryAfter(value: string | null): { text: string; disable: boolean; seconds?: number } | null {
  if (!value) {
    return null;
  }
  const trimmed = value.trim();
  if (/^\d+$/.test(trimmed)) {
    return { text: `Try again in ${trimmed} seconds.`, disable: true, seconds: Number(trimmed) };
  }
  const when = Date.parse(trimmed);
  if (!Number.isNaN(when)) {
    const seconds = Math.max(1, Math.ceil((when - Date.now()) / 1000));
    return { text: `Try again in ${seconds} seconds.`, disable: true, seconds };
  }
  return { text: "Try again later.", disable: false };
}
