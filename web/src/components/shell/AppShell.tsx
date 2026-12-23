import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
} from "react";
import { lookupDoc, navEntries, visibleNavEntries, type SectionId } from "../../nav";
import { pageFromPath, pagePath, type PageId } from "../../route";
import { openBeside, useFocusTrap } from "../../hooks/useFocusTrap";
import type { ExpertToolsStatus, ToolLinks } from "../../api/auth";
import { errorMessage, fetchStatus, isStatusPayload, type StatusComponent } from "../../api/status";
import Icon, { EngineMark } from "../icons";
import BrandLogo from "../BrandLogo";
import { confirmLeave, leaveNeedsAnswer, oneTimeTicketOpen } from "../leaveGuard";
import NavigationSearch from "../search/NavigationSearch";
import { indexLengths } from "../../features/data/indexLengths";
import { terminalSession, useTerminal } from "../../features/terminal/session";
import OverviewPage from "../../features/overview/OverviewPage";
import DatabasesPage from "../../features/postgres/DatabasesPage";
import { SectionPage } from "../../features/pages/Placeholders";
import ChangePasswordDialog from "../../features/auth/ChangePasswordDialog";
import { displayText } from "../../text/displayText";
import ThemeToggle from "../ThemeToggle";

export type OAuthResult = "connected" | "failed";

type AppShellProps = {
  username: string;
  csrf: string;
  toolLinks: ToolLinks;
  expertTools?: ExpertToolsStatus;
  version?: string;
  oauthResult?: OAuthResult | null;
  onLogout: () => void;
  onPasswordChanged: () => void;
  loggingOut: boolean;
};

const emptyExpertTools: ExpertToolsStatus = {};
const NAV_GROUPS = ["Overview", "PostgreSQL", "Redis", "Audit", "System", "Documentation"];
const sessionExpired = "Your session has expired. Sign in again to continue.";
const statusUnavailable = "Component status is unavailable. Try again.";
const HEALTH_COMPONENT_IDS: StatusComponent["id"][] = ["redgres_state", "postgres_direct", "pgbouncer", "redis"];

type AggregateHealthState = "loading" | "healthy" | "degraded" | "unavailable";

/** Each history entry knows its place, so a Back that is stopped can be undone exactly. */
function entryIndex(state: unknown): number | null {
  const index = (state as { index?: unknown } | null)?.index;
  return typeof index === "number" ? index : null;
}

/** The open article is part of the history entry, not of the address, so Back returns to the list. */
function entryArticle(state: unknown): string | null {
  const article = (state as { article?: unknown } | null)?.article;
  return typeof article === "string" ? (lookupDoc(article)?.id ?? null) : null;
}

/** A click that asks for a new tab or window belongs to the browser. */
function opensElsewhere(event: ReactMouseEvent): boolean {
  return event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}

/** Pages that show a list and what was opened from it. Their own entry leads back to the list. */
const listPages: SectionId[] = ["postgres", "redis", "redis-keys"];

export default function AppShell({ username, csrf, toolLinks, expertTools = emptyExpertTools, version, oauthResult = null, onLogout, onPasswordChanged, loggingOut }: AppShellProps) {
  const [section, setSection] = useState<PageId>(() =>
    oauthResult ? "domain" : pageFromPath(window.location.pathname),
  );
  const [oauthNotice, setOAuthNotice] = useState(oauthResult);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerUsed, setDrawerUsed] = useState(false);
  const [ownerOpen, setOwnerOpen] = useState(false);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [focusDatabase, setFocusDatabase] = useState<string | null>(null);
  const [focusUsername, setFocusUsername] = useState<string | null>(null);
  const [focusArticle, setFocusArticle] = useState<string | null>(() =>
    section === "docs" ? entryArticle(window.history.state) : null,
  );
  const [focusPlace, setFocusPlace] = useState<string | null>(null);
  const [focusKeys, setFocusKeys] = useState("");
  const [visit, setVisit] = useState(0);
  const [focusNonce, setFocusNonce] = useState(0);
  const [postgresCreateIntent, setPostgresCreateIntent] = useState(false);
  const [statusComponents, setStatusComponents] = useState<StatusComponent[] | null>(null);
  const [statusError, setStatusError] = useState("");
  const [statusLoading, setStatusLoading] = useState(true);
  const menuButtonRef = useRef<HTMLButtonElement>(null);
  const searchButtonRef = useRef<HTMLButtonElement>(null);
  const drawerRef = useRef<HTMLDivElement>(null);
  const ownerMenuRef = useRef<HTMLDivElement>(null);
  const ownerButtonRef = useRef<HTMLButtonElement>(null);
  const ownerOpensAtEnd = useRef(false);
  /** The step of the history that opened an article from the list of articles. */
  const openedFromList = useRef<number | null>(null);
  const mainRef = useRef<HTMLElement>(null);
  const shownSection = useRef(section);
  const historyIndex = useRef(0);
  /** Set while a stopped Back or Forward is being undone; `then` runs once it is. */
  const undoing = useRef<{ then: (() => void) | null } | null>(null);
  const statusAbortRef = useRef<AbortController | null>(null);

  useFocusTrap(drawerRef, drawerOpen, menuButtonRef);

  // What the pages keep between visits goes with the session.
  useEffect(
    () => () => {
      indexLengths.clear();
      terminalSession.forget();
    },
    [],
  );

  useEffect(() => {
    const article = focusArticle ? lookupDoc(focusArticle) : undefined;
    document.title = `${article?.title ?? sectionTitleSafe(section)} — Redgres`;
  }, [section, focusArticle]);

  useEffect(() => {
    if (shownSection.current === section) {
      return;
    }
    shownSection.current = section;
    // A chosen database, user or article takes focus itself, and so do Create and the terminal.
    if (focusDatabase || focusUsername || focusArticle || postgresCreateIntent) {
      return;
    }
    if (section === "terminal" && mainRef.current?.contains(document.activeElement)) {
      return;
    }
    const heading = mainRef.current?.querySelector("h1");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus({ preventScroll: true });
    }
  }, [section]);

  // With the first commit: a plain effect may run after the first click.
  useLayoutEffect(() => {
    historyIndex.current = entryIndex(window.history.state) ?? 0;
    window.history.replaceState({ index: historyIndex.current, article: focusArticle }, "", pagePath(section));
    function onPopState(event: PopStateEvent) {
      const from = historyIndex.current;
      const to = entryIndex(event.state);
      if (undoing.current && to === from) {
        const { then } = undoing.current;
        undoing.current = null;
        then?.();
        return;
      }
      if (leaveNeedsAnswer()) {
        if (to === from) {
          return;
        }
        closeOverlays();
        if (to === null) {
          pushEntry(shownSection.current);
          confirmLeave(() => window.history.back());
          return;
        }
        const undo: { then: (() => void) | null } = { then: null };
        undoing.current = undo;
        window.history.go(from - to);
        confirmLeave(() => {
          const replay = () => window.history.go(to - from);
          if (undoing.current === undo) {
            undo.then = replay;
          } else {
            replay();
          }
        });
        return;
      }
      historyIndex.current = to ?? from + 1;
      if (to === null) {
        window.history.replaceState({ index: historyIndex.current }, "");
      }
      setPostgresCreateIntent(false);
      setFocusDatabase(null);
      setFocusUsername(null);
      setFocusArticle(entryArticle(event.state));
      setFocusPlace(null);
      setOAuthNotice(null);
      closeOverlays();
      setPasswordOpen(false);
      setSection(pageFromPath(window.location.pathname));
    }
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  useEffect(() => {
    statusAbortRef.current?.abort();
    const controller = new AbortController();
    statusAbortRef.current = controller;
    void loadStatus(controller);
    return () => controller.abort();
  }, []);

  async function loadStatus(controller: AbortController) {
    // The last answer stays on the page until the new one arrives.
    setStatusLoading(true);
    setStatusError("");
    try {
      const result = await fetchStatus({ signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && isStatusPayload(result.body)) {
        setStatusComponents(result.body.components);
        return;
      }
      if (result.status === 401) {
        setStatusComponents(null);
        setStatusError(sessionExpired);
        return;
      }
      setStatusComponents(null);
      setStatusError(errorMessage(result.body, statusUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setStatusComponents(null);
      setStatusError(statusUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setStatusLoading(false);
      }
    }
  }

  function refreshStatus() {
    statusAbortRef.current?.abort();
    const controller = new AbortController();
    statusAbortRef.current = controller;
    void loadStatus(controller);
  }

  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      const target = event.target as HTMLElement | null;
      const typing =
        target &&
        (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.isContentEditable);
      if (event.key === "Escape") {
        setDrawerOpen(false);
        setOwnerOpen(false);
        setSearchOpen(false);
        return;
      }
      if (typing) {
        return;
      }
      if (event.key === "/" || ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k")) {
        event.preventDefault();
        // An open dialog would go away with what was typed in it.
        if (oneTimeTicketOpen() || openBeside(drawerRef.current)) {
          return;
        }
        setDrawerOpen(false);
        setOwnerOpen(false);
        setSearchOpen(true);
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  useEffect(() => {
    if (!ownerOpen) {
      return;
    }
    const items = ownerItems();
    items[ownerOpensAtEnd.current ? items.length - 1 : 0]?.focus();
    ownerOpensAtEnd.current = false;
    function onPointer(event: MouseEvent) {
      if (ownerMenuRef.current && !ownerMenuRef.current.contains(event.target as Node)) {
        setOwnerOpen(false);
      }
    }
    document.addEventListener("mousedown", onPointer);
    return () => document.removeEventListener("mousedown", onPointer);
  }, [ownerOpen]);

  function acceptStatus(components: StatusComponent[] | null, error: string) {
    statusAbortRef.current?.abort();
    setStatusComponents(components);
    setStatusError(error);
    setStatusLoading(false);
  }

  function closeOverlays() {
    setDrawerOpen(false);
    setSearchOpen(false);
    setOwnerOpen(false);
  }

  function pushEntry(page: PageId, article: string | null = null) {
    historyIndex.current += 1;
    window.history.pushState({ index: historyIndex.current, article }, "", pagePath(page));
  }

  function showPage(page: PageId, article: string | null = null) {
    if (window.location.pathname !== pagePath(page) || entryArticle(window.history.state) !== article) {
      pushEntry(page, article);
      if (window.scrollY > 0) {
        window.scrollTo(0, 0);
      }
    }
    setSection(page);
    closeOverlays();
  }

  /** The question appears in the ticket, so nothing may cover it. */
  function leave(proceed: () => void) {
    if (leaveNeedsAnswer()) {
      closeOverlays();
    }
    confirmLeave(proceed);
  }

  function go(id: SectionId) {
    const nextSection = id === "postgres-create" ? "postgres" : id;
    if (nextSection === section && !listPages.includes(id)) {
      openSection(id, nextSection);
      return;
    }
    if (nextSection === section) {
      leave(() => {
        setFocusDatabase(null);
        setFocusUsername(null);
        setVisit((n) => n + 1);
        openSection(id, nextSection);
      });
      return;
    }
    leave(() => openSection(id, nextSection));
  }

  function openSection(id: SectionId, nextSection: PageId) {
    setPostgresCreateIntent(id === "postgres-create");
    setFocusArticle(null);
    setFocusPlace(null);
    setOAuthNotice(null);
    if (nextSection !== "postgres") {
      setFocusDatabase(null);
    }
    if (nextSection !== "redis") {
      setFocusUsername(null);
    }
    setFocusKeys("");
    showPage(nextSection);
  }

  function selectDatabase(name: string) {
    leave(() => {
      setFocusDatabase(name);
      setFocusNonce((n) => n + 1);
      openSection("postgres", "postgres");
    });
  }

  function selectAclUser(name: string) {
    leave(() => {
      setFocusUsername(name);
      setFocusNonce((n) => n + 1);
      openSection("redis", "redis");
    });
  }

  function showKeys(prefix: string) {
    leave(() => {
      openSection("redis-keys", "redis-keys");
      setFocusKeys(prefix);
    });
  }

  /** Puts a command of the documentation at the prompt of the terminal, without running it. */
  function tryCommand(text: string) {
    leave(() => {
      terminalSession.put(text);
      openSection("terminal", "terminal");
    });
  }

  function selectArticle(id: string, place?: string) {
    const article = lookupDoc(id);
    if (!article) {
      go("docs");
      return;
    }
    leave(() => {
      const fromList = section === "docs" && focusArticle === null;
      setFocusDatabase(null);
      setFocusUsername(null);
      setFocusArticle(article.id);
      setFocusPlace(place ?? null);
      setFocusNonce((n) => n + 1);
      showPage("docs", article.id);
      openedFromList.current = fromList ? historyIndex.current : null;
    });
  }

  function ownerItems(): HTMLElement[] {
    return Array.from(
      ownerMenuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled)') ?? [],
    );
  }

  function onOwnerMenuKeyDown(event: ReactKeyboardEvent) {
    if (event.key === "Escape" || event.key === "Tab") {
      // Tab then moves on from the button, as if the menu had not been there.
      ownerButtonRef.current?.focus();
      setOwnerOpen(false);
      return;
    }
    const items = ownerItems();
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = { ArrowDown: at + 1, ArrowUp: at - 1 + items.length, Home: 0, End: items.length - 1 }[event.key];
    if (next !== undefined) {
      event.preventDefault();
      items[next % items.length]?.focus();
    }
  }

  function openDrawer() {
    setOwnerOpen(false);
    setSearchOpen(false);
    setDrawerUsed(true);
    setDrawerOpen(true);
  }

  function openSearch() {
    setDrawerOpen(false);
    setOwnerOpen(false);
    setSearchOpen(true);
  }

  const aggregateHealth = aggregateHealthState(statusComponents, statusError, statusLoading);

  const nav = <PrimaryNav section={section} onSelect={go} />;

  return (
    <div className="app-shell">
      <div className="shell-content" inert={drawerOpen || searchOpen}>
        <a
          className="skip-link"
          href="#content"
          onClick={(event) => {
            // A fragment would add a history entry and stay in the address.
            event.preventDefault();
            mainRef.current?.focus();
          }}
        >
          Skip to content
        </a>
        <aside className="app-sidebar" aria-label="Redgres">
          <div className="brand">
            <PageLink id="overview" className="brand-home" label="Redgres home" onSelect={go}>
              <BrandLogo />
            </PageLink>
          </div>
          {nav}
          <div className="sidebar-footer">
            <AggregateHealth state={aggregateHealth} />
            {version ? <span className="sidebar-footer-version">{displayText(version)}</span> : null}
          </div>
        </aside>

        <div className="app-main">
          <header className="topbar">
            <button
              ref={menuButtonRef}
              type="button"
              className="icon-button drawer-toggle"
              aria-label="Open menu"
              title="Open menu"
              onClick={openDrawer}
            >
              <Icon name="menu" size={20} />
            </button>
            <button
              ref={searchButtonRef}
              type="button"
              className="search-trigger"
              aria-label="Search"
              onClick={openSearch}
            >
              <Icon name="search" />
              <span className="search-trigger-label">Search</span>
              <kbd aria-hidden="true">/</kbd>
            </button>
            <div className="topbar-end">
              <button type="button" className="topbar-health" onClick={() => go("system")}>
                <AggregateHealth state={aggregateHealth} />
              </button>
              <button
                type="button"
                className="icon-button help-button"
                aria-label="Help"
                title="Help"
                onClick={() => go("docs")}
              >
                <Icon name="help" size={20} />
              </button>
              <ThemeToggle />
              <div className="owner-menu" ref={ownerMenuRef}>
                <button
                  ref={ownerButtonRef}
                  type="button"
                  className="owner-button"
                  aria-label={username}
                  aria-expanded={ownerOpen}
                  aria-haspopup="menu"
                  onClick={() => setOwnerOpen((value) => !value)}
                  onKeyDown={(event) => {
                    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                      event.preventDefault();
                      ownerOpensAtEnd.current = event.key === "ArrowUp";
                      setOwnerOpen(true);
                    }
                  }}
                >
                  <span className="owner-initial" aria-hidden="true">
                    {displayText(username).slice(0, 1).toUpperCase()}
                  </span>
                  <span className="owner-name">{username}</span>
                  <Icon name="chevron-down" size={14} />
                </button>
                {/* Stays in the page, so that it can fade out. */}
                <div className="owner-dropdown" hidden={!ownerOpen} role="menu" aria-label={username} onKeyDown={onOwnerMenuKeyDown}>
                  <button
                    type="button"
                    role="menuitem"
                    tabIndex={-1}
                    onClick={() => {
                      setOwnerOpen(false);
                      leave(() => setPasswordOpen(true));
                    }}
                  >
                    <Icon name="password" />
                    Change password
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    tabIndex={-1}
                    disabled={loggingOut}
                    onClick={() => leave(onLogout)}
                  >
                    <Icon name="sign-out" />
                    Sign out
                  </button>
                </div>
              </div>
            </div>
          </header>
          <main ref={mainRef} className="workspace" tabIndex={-1}>
            {section === "overview" ? (
              <OverviewPage
                csrf={csrf}
                toolLinks={toolLinks}
                onNavigate={go}
                statusComponents={statusComponents}
                statusError={statusError}
                statusLoading={statusLoading}
                onRefreshStatus={refreshStatus}
              />
            ) : section === "postgres" ? (
              <DatabasesPage
                key={visit}
                csrf={csrf}
                focusDatabase={focusDatabase}
                focusNonce={focusNonce}
                openCreate={postgresCreateIntent}
                onCreateIntentConsumed={() => setPostgresCreateIntent(false)}
              />
            ) : (
              <SectionPage
                key={`${section} ${visit}`}
                section={section}
                csrf={csrf}
                toolLinks={toolLinks}
                expertTools={expertTools}
                oauthResult={oauthNotice}
                onStatus={acceptStatus}
                focusUsername={focusUsername}
                focusKeys={focusKeys}
                onShowKeys={showKeys}
                focusArticle={focusArticle}
                focusPlace={focusPlace}
                focusNonce={focusNonce}
                onSelectArticle={selectArticle}
                onNavigate={go}
                onTryCommand={tryCommand}
                onBackToDocs={() => {
                  // The list is the step before this one, so going back does not add another.
                  if (openedFromList.current === historyIndex.current) {
                    window.history.back();
                  } else {
                    go("docs");
                  }
                }}
              />
            )}
          </main>
        </div>
      </div>

      {drawerUsed ? (
        <div className="drawer-backdrop" hidden={!drawerOpen} inert={!drawerOpen} onClick={() => setDrawerOpen(false)}>
          <div
            ref={drawerRef}
            className="nav-drawer"
            role="dialog"
            aria-modal="true"
            aria-label="Navigation"
            onClick={(event) => event.stopPropagation()}
          >
            <div className="nav-drawer-head">
              <BrandLogo />
              <button type="button" className="icon-button" aria-label="Close menu" title="Close menu" onClick={() => setDrawerOpen(false)}>
                <Icon name="close" size={20} />
              </button>
            </div>
            {nav}
          </div>
        </div>
      ) : null}

      <NavigationSearch
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        onSelect={go}
        onSelectDatabase={selectDatabase}
        onSelectAclUser={selectAclUser}
        onSelectArticle={selectArticle}
        restoreFocusRef={searchButtonRef}
      />

      {passwordOpen ? (
        <ChangePasswordDialog
          csrf={csrf}
          returnFocusRef={ownerMenuRef}
          onClose={() => setPasswordOpen(false)}
          onSuccess={onPasswordChanged}
        />
      ) : null}
    </div>
  );
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function aggregateHealthState(
  components: StatusComponent[] | null,
  error: string,
  loading: boolean,
): AggregateHealthState {
  if (loading && components === null && error === "") {
    return "loading";
  }
  if (error !== "" || components === null || components.length === 0) {
    return "unavailable";
  }
  const byId = new Map(components.map((component) => [component.id, component]));
  // A service nobody set up is not a fault, as on the overview.
  const fine = ["ok", "not_configured", "not_implemented"];
  return HEALTH_COMPONENT_IDS.every((id) => fine.includes(byId.get(id)?.state ?? "")) ? "healthy" : "degraded";
}

function AggregateHealth({ state }: { state: AggregateHealthState }) {
  const copy =
    state === "healthy"
      ? "Healthy"
      : state === "degraded"
        ? "Degraded"
        : state === "unavailable"
          ? "Health unavailable"
          : "Checking health";
  return (
    <span
      className={`aggregate-health aggregate-health-${state}`}
      aria-live="polite"
      aria-atomic="true"
      aria-label={`Aggregate health: ${copy}`}
    >
      <span className="health-mark" aria-hidden="true" />
      <span className="aggregate-health-copy">{copy}</span>
    </span>
  );
}

/** A page is a link, so it can also be opened in a new tab. */
function PageLink({
  id,
  className,
  label,
  current = false,
  onSelect,
  children,
}: {
  id: PageId;
  className: string;
  label?: string;
  current?: boolean;
  onSelect: (id: SectionId) => void;
  children: ReactNode;
}) {
  return (
    <a
      href={pagePath(id)}
      className={className}
      draggable={false}
      aria-label={label}
      title={label}
      aria-current={current ? "page" : undefined}
      onClick={(event) => {
        if (!opensElsewhere(event)) {
          event.preventDefault();
          onSelect(id);
        }
      }}
    >
      {children}
    </a>
  );
}

function PrimaryNav({
  section,
  onSelect,
}: {
  section: SectionId;
  onSelect: (id: SectionId) => void;
}) {
  const shellPhase = useTerminal().phase;
  const shellOpen = shellPhase === "open" || shellPhase === "connecting" || shellPhase === "lost";
  return (
    <nav className="app-nav" aria-label="Primary">
      {NAV_GROUPS.map((group) => {
        const items = visibleNavEntries(section).filter((entry) => entry.group === group);
        const service = items[0]?.service ?? null;
        return (
          <div key={group} className="nav-group">
            {service ? (
              <p className="nav-group-label">
                <EngineMark service={service} size={14} />
                {group}
              </p>
            ) : null}
            {items.map((entry) => {
              const current = section === entry.id;
              const content = (
                <>
                  <Icon name={entry.icon} solid={current} />
                  <span className="nav-item-label">{entry.label}</span>
                  {entry.id === "terminal" && shellOpen ? (
                    <span className="nav-item-open" title="A shell is open">
                      <span className="visually-hidden">, a shell is open</span>
                    </span>
                  ) : null}
                </>
              );
              if (entry.id === "postgres-create") {
                return (
                  <button
                    key={entry.id}
                    type="button"
                    className="nav-item nav-item-action"
                    title={entry.label}
                    onClick={() => onSelect(entry.id)}
                  >
                    {content}
                  </button>
                );
              }
              return (
                <PageLink
                  key={entry.id}
                  id={entry.id}
                  current={current}
                  className={["nav-item", current ? "nav-item-active" : "", entry.service ? `nav-item-${entry.service}` : ""]
                    .filter(Boolean)
                    .join(" ")}
                  onSelect={onSelect}
                >
                  {content}
                </PageLink>
              );
            })}
          </div>
        );
      })}
    </nav>
  );
}

function sectionTitleSafe(id: SectionId): string {
  const found = navEntries.find((entry) => entry.id === id) ?? {
    group: "Overview",
    label: "Overview",
  };
  if (found.group === found.label) {
    return found.label;
  }
  return `${found.group} · ${found.label}`;
}
