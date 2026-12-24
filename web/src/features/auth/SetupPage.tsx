import { FormEvent, useEffect, useId, useRef, useState } from "react";
import { checkSetupLink, createOwner, errorMessage } from "../../api/auth";
import { loadMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import AuthFrame from "./AuthFrame";
import { makeSetupLink } from "./commands";
import LockoutText from "./LockoutText";
import { judgePassword, minimumLength } from "./newPassword";
import PasswordInput from "./PasswordInput";
import { useLockout } from "./useLockout";
import type { SetupLink } from "./useSetupLink";
import { isPrivateConnection } from "../../connection";

type SetupPageProps = {
  link: SetupLink;
  /** The account is there and the browser is signed in. */
  onCreated: () => void;
};

type LinkState = "checking" | "good" | "refused" | "unknown";

const wholeToken = /^[A-Za-z0-9_-]{43}$/;

function isRefused(result: ApiResult<ApiErrorBody>): boolean {
  return result.status === 403 && result.body.error?.code === "setup_link_invalid";
}

/** Where the owner of a new server creates the account, with a link that root made on the server. */
export default function SetupPage({ link, onCreated }: SetupPageProps) {
  const [state, setState] = useState<LinkState>("checking");
  const [attempt, setAttempt] = useState(0);
  const [problem, setProblem] = useState("");
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [error, setError] = useState("");
  const [usernameProblem, setUsernameProblem] = useState("");
  /** What the server said about the password, or that it was sent before it was fine. */
  const [passwordProblem, setPasswordProblem] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const checkAgain = () => setAttempt((count) => count + 1);
  const lockout = useLockout(() => {
    setError("");
    checkAgain();
  });
  const errorId = useId();
  const usernameId = useId();
  const passwordId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const whole = wholeToken.test(link.token);

  useEffect(() => {
    passwordRef.current?.focus();
    return () => setPassword("");
  }, []);

  useEffect(() => {
    if (!whole) {
      return;
    }
    const controller = new AbortController();
    setState("checking");
    setError("");
    if (lockout.locked) {
      lockout.clear();
    }
    checkSetupLink(link.token, controller.signal).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 204) {
          setState("good");
        } else if (isRefused(result)) {
          setState("refused");
        } else if (result.status === 429) {
          setState("good");
          setError(errorMessage(result.body, "Too many attempts. Try again later."));
          lockout.start(result.retryAfter);
        } else {
          setState("unknown");
          setProblem(loadMessage(result, "your link could not be checked"));
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setState("unknown");
          setProblem(loadMessage(null, "your link could not be checked"));
        }
      },
    );
    return () => controller.abort();
  }, [link, whole, attempt]);

  // The form is gone, and the focus with it. What stands there now is read from its heading.
  const formShown = whole && (state === "checking" || state === "good");
  const formWasShown = useRef(formShown);
  useEffect(() => {
    if (formWasShown.current && !formShown) {
      headingRef.current?.focus();
    } else if (!formWasShown.current && formShown) {
      passwordRef.current?.focus();
    }
    formWasShown.current = formShown;
  }, [formShown]);

  const verdict = judgePassword(password, username);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting || state !== "good") {
      return;
    }
    setError("");
    setUsernameProblem("");
    setPasswordProblem("");
    if (username.trim() === "") {
      setUsernameProblem("Enter a username.");
      usernameRef.current?.focus();
      return;
    }
    if (!verdict.fine) {
      setPasswordProblem(verdict.text);
      passwordRef.current?.focus();
      return;
    }
    // A password manager saves what stands in a password field.
    setShown(false);
    setSubmitting(true);
    try {
      const result = await createOwner(link.token, username, password);
      if (result.status === 200 && result.body.csrf_token) {
        setPassword("");
        onCreated();
        return;
      }
      if (isRefused(result)) {
        setPassword("");
        setState("refused");
        return;
      }
      const fields = result.status === 422 ? result.body.error?.fields : undefined;
      if (fields?.username) {
        setUsernameProblem("This username cannot be used.");
        usernameRef.current?.focus();
      } else if (fields?.password) {
        setPasswordProblem(
          fields.password === "too_long" ? "This password is too long." : `Use at least ${minimumLength} characters, and not your username.`,
        );
        passwordRef.current?.focus();
      } else {
        setError(errorMessage(result.body, "Redgres did not answer, so your account may not be there yet."));
        if (result.status === 429) {
          lockout.start(result.retryAfter);
        }
      }
    } catch {
      setError("Redgres did not answer, so your account may not be there yet.");
    } finally {
      setSubmitting(false);
    }
  }

  if (!formShown) {
    return !whole || state === "refused" ? (
      <AuthFrame
        heading={whole ? "This link does not work" : "This link is not complete"}
        headingRef={headingRef}
        sentence={
          whole
            ? "It was used already or is too old. If you have an account, sign in. If not, this command on your server makes a new link."
            : "A part of it is missing. Copy all of it from your server, or make a new one there with this command."
        }
      >
        <div className="login-form">
          <CopyCommand text={makeSetupLink} label="Copy the command for the server" />
          <a className="text-button" href="/">
            Sign in
          </a>
        </div>
      </AuthFrame>
    ) : (
      <AuthFrame heading="Create your account" headingRef={headingRef} sentence={sentence}>
        <div className="login-form">
          <LoadProblem text={problem} onRetry={checkAgain} />
        </div>
      </AuthFrame>
    );
  }

  const checking = state === "checking";
  const describedBy = error || lockout.text ? errorId : "";
  return (
    <AuthFrame heading="Create your account" sentence={sentence}>
      <form className="login-form" onSubmit={handleSubmit} aria-busy={submitting || checking} noValidate>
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
            maxLength={64}
            value={username}
            onChange={(event) => {
              setUsername(event.target.value);
              setUsernameProblem("");
            }}
            required
            aria-invalid={usernameProblem ? true : undefined}
            aria-describedby={`${describedBy} ${usernameProblem ? usernameId : ""}`.trim() || undefined}
          />
          {usernameProblem ? (
            <p id={usernameId} className="field-problem" role="alert">
              {usernameProblem}
            </p>
          ) : null}
        </div>
        <div className="login-field">
          <label htmlFor="password">Password</label>
          <PasswordInput
            ref={passwordRef}
            id="password"
            name="password"
            shown={shown}
            onShownChange={setShown}
            autoComplete="new-password"
            minLength={minimumLength}
            value={password}
            onChange={(event) => {
              setPassword(event.target.value);
              setPasswordProblem("");
            }}
            required
            aria-invalid={passwordProblem ? true : undefined}
            aria-describedby={`${describedBy} ${passwordId}`.trim()}
          />
          {passwordProblem ? (
            <p id={passwordId} className="field-problem" role="alert">
              {passwordProblem}
            </p>
          ) : (
            <p id={passwordId} className="field-hint password-verdict">
              {verdict.fine ? <Icon name="check" size={14} /> : null}
              {verdict.text}
            </p>
          )}
          {/* The count is for the eyes. This says once that it is enough. */}
          <p className="visually-hidden" role="status">
            {verdict.fine ? "The password is long enough." : ""}
          </p>
        </div>
        <button
          type="submit"
          className="primary-button"
          disabled={lockout.locked}
          aria-disabled={submitting || checking || undefined}
        >
          {checking ? "Checking your link" : "Create account"}
        </button>
        {isPrivateConnection() ? null : (
          <p className="muted-copy">This address is not encrypted. Change this password once your domain works.</p>
        )}
      </form>
    </AuthFrame>
  );
}

const sentence = "This console has one account, and it is yours.";
