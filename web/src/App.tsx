import { useCallback, useEffect, useState } from "react";
import {
  errorMessage,
  fetchSession,
  logout,
  parseExpertTools,
  parseSignInBefore,
  parseToolLinks,
  type ExpertToolsStatus,
  type SignInBefore,
  type PasswordFollowers,
  type ToolLinks,
} from "./api/auth";
import { sessionEnd, subscribeCsrf, subscribeSessionExpired, type SessionEnd } from "./api/client";
import AppShell, { type OAuthResult } from "./components/shell/AppShell";
import { copiesPassword } from "./features/backups/copiesPassword";
import { turnTerminalOn } from "./features/terminal/commands";
import LoginPage from "./features/auth/LoginPage";
import { sessionNotice } from "./features/auth/sessionNotice";
import SetupPage from "./features/auth/SetupPage";
import { useSetupLink } from "./features/auth/useSetupLink";
import { useSignOutEverywhere } from "./hooks/useSignOutEverywhere";
import { parseServerSystem, ServerSystemContext, type ServerSystem } from "./serverSystem";

const signedOutElsewhere = "You signed out in another tab.";

const followers = [
  { id: "terminal", name: "the terminal", command: turnTerminalOn },
  { id: "copies", name: "the helper for your copies", command: copiesPassword },
] as const;

/** For what did not take the new password over. It is the owner who has to act then. */
function noticeAfter(changed: PasswordFollowers): SignedOut | undefined {
  const behind = followers.filter(({ id }) => changed[id] === "unchanged" || changed[id] === "unknown");
  if (behind.length === 0) {
    return undefined;
  }
  const names = behind.map(({ name }) => name).join(" and ");
  const [ask, they, them, give] =
    behind.length > 1 ? ["ask", "they", "them", "These commands on the server give"] : ["asks", "it", "it", "This command on the server gives"];
  const why = behind.some(({ id }) => changed[id] === "unknown")
    ? `${names} did not answer. If you use ${them}, ${they} may still ask for the old password.`
    : `${names} still ${ask} for the old one.`;
  return { notice: `Your password is changed, but ${why} ${give} ${them} the new one.`, command: behind.map(({ command }) => command).join(" && ") };
}

/** Why somebody is signed out, and what to do on the server. */
type SignedOut = { notice: string; command: string };

type View =
  | { kind: "loading" }
  | { kind: "login"; notice?: string; command?: string }
  | {
      kind: "shell";
      username: string;
      csrf: string;
      toolLinks: ToolLinks;
      expertTools: ExpertToolsStatus;
      version?: string;
      system: ServerSystem;
      signInBefore: SignInBefore | null;
    };

function shellFromSession(body: {
  owner?: { username?: string };
  csrf_token?: string;
  tool_links?: unknown;
  expert_tools?: unknown;
  version?: unknown;
  system?: unknown;
  sign_in?: unknown;
}): View | null {
  // An empty one opens the console too: the server has no room to write a new token. The
  // first change after that asks for one (see apiRequest).
  if (!body.owner?.username || typeof body.csrf_token !== "string") {
    return null;
  }
  return {
    kind: "shell",
    username: body.owner.username,
    csrf: body.csrf_token,
    toolLinks: parseToolLinks(body.tool_links),
    expertTools: parseExpertTools(body.expert_tools),
    version: typeof body.version === "string" && body.version !== "" ? body.version : undefined,
    system: parseServerSystem(body.system),
    signInBefore: parseSignInBefore(body.sign_in),
  };
}

/** The Cloudflare callback returns to /?oauth=connected or /?oauth=failed. */
function oauthResultFromSearch(search: string): OAuthResult | null {
  const value = new URLSearchParams(search).get("oauth");
  return value === "connected" || value === "failed" ? value : null;
}

export default function App() {
  const [oauthResult, setOAuthResult] = useState(() => oauthResultFromSearch(window.location.search));
  const [view, setView] = useState<View>({ kind: "loading" });
  const [loggingOut, setLoggingOut] = useState(false);
  const [sessionError, setSessionError] = useState("");
  const { link: setupLink, leave: leaveSetup } = useSetupLink();

  useEffect(() => {
    const controller = new AbortController();
    fetchSession()
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200) {
          const next = shellFromSession(result.body);
          if (next) {
            // With an account there is nothing to set up.
            leaveSetup();
            setView(next);
            return;
          }
        }
        const end = sessionEnd(result.body);
        setView(end ? { kind: "login", notice: sessionNotice(end) } : { kind: "login" });
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setView({ kind: "login" });
        }
      });
    return () => controller.abort();
  }, [leaveSetup]);

  useEffect(() => {
    if (oauthResult) {
      window.history.replaceState(window.history.state, "", window.location.pathname);
    }
  }, [oauthResult]);

  const leaveShell = useCallback((notice: string) => {
    setOAuthResult(null);
    setView((current) => (current.kind === "shell" ? { kind: "login", notice } : current));
  }, []);
  const tellOtherTabs = useSignOutEverywhere(useCallback(() => leaveShell(signedOutElsewhere), [leaveShell]));

  useEffect(() => {
    const stopCsrf = subscribeCsrf((csrf) => {
      setView((current) => (current.kind === "shell" ? { ...current, csrf } : current));
    });
    // Leaving the shell unmounts every page, which clears tickets and other
    // sensitive state before the sign-in form appears.
    const stopExpired = subscribeSessionExpired((end: SessionEnd | null) => leaveShell(sessionNotice(end)));
    return () => {
      stopCsrf();
      stopExpired();
    };
  }, [leaveShell]);

  // The session can end on another computer while this tab is out of sight and asks for nothing.
  const inShell = view.kind === "shell";
  useEffect(() => {
    if (!inShell) {
      return;
    }
    function check() {
      if (document.visibilityState === "visible") {
        fetchSession().then(
          ({ status, body }) => {
            if (status === 401) {
              leaveShell(sessionNotice(sessionEnd(body)));
            } else if (status === 200 && body.csrf_token) {
              // Every answer carries a new token, and the one before it no longer counts.
              const csrf = body.csrf_token;
              setView((current) => (current.kind === "shell" ? { ...current, csrf } : current));
            }
          },
          () => {},
        );
      }
    }
    document.addEventListener("visibilitychange", check);
    return () => document.removeEventListener("visibilitychange", check);
  }, [inShell, leaveShell]);

  function showSignedOut(said?: SignedOut) {
    tellOtherTabs();
    setOAuthResult(null);
    window.history.replaceState(window.history.state, "", "/");
    setView({ kind: "login", ...said });
  }

  async function handleLogout() {
    if (view.kind !== "shell") {
      return;
    }
    setLoggingOut(true);
    setSessionError("");
    try {
      const result = await logout(view.csrf);
      if (result.status === 200 || result.status === 401) {
        showSignedOut();
        return;
      }
      setSessionError(errorMessage(result.body, "Sign-out failed"));
    } finally {
      setLoggingOut(false);
    }
  }

  if (view.kind === "loading") {
    return (
      <div className="boot">
        <p>Checking session.</p>
      </div>
    );
  }

  /** The browser has a new session: open the console with it. */
  function enterConsole() {
    setSessionError("");
    leaveSetup();
    setView({ kind: "loading" });
    void fetchSession()
      .then((result) => {
        if (result.status === 200) {
          const next = shellFromSession(result.body);
          if (next) {
            setView(next);
            return;
          }
        }
        setView({ kind: "login" });
      })
      .catch(() => {
        setView({ kind: "login" });
      });
  }

  if (view.kind === "login") {
    return setupLink ? (
      <SetupPage link={setupLink} onCreated={enterConsole} />
    ) : (
      <LoginPage notice={view.notice} command={view.command} onSuccess={enterConsole} />
    );
  }

  return (
    <>
      {sessionError ? (
        <p className="form-error shell-banner" role="alert">
          {sessionError}
        </p>
      ) : null}
      <ServerSystemContext.Provider value={view.system}>
        <AppShell
          username={view.username}
          csrf={view.csrf}
          toolLinks={view.toolLinks}
          expertTools={view.expertTools}
          version={view.version}
          signInBefore={view.signInBefore}
          onLogout={() => void handleLogout()}
          oauthResult={oauthResult}
          onPasswordChanged={(changed) => showSignedOut(noticeAfter(changed))}
          loggingOut={loggingOut}
        />
      </ServerSystemContext.Provider>
    </>
  );
}
