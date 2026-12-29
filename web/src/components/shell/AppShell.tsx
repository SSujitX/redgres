import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { lookupDoc, navEntries, treeOf, type PagePart, type SectionId, type SettingsPart, type TreeId, type UpdatesPart } from "../../nav";
import { pageFromPath, pagePath, type PageId } from "../../route";
import { openBeside, useFocusTrap } from "../../hooks/useFocusTrap";
import type { ExpertToolsStatus, PasswordFollowers, SignInBefore, ToolLinks } from "../../api/auth";
import Icon from "../icons";
import BrandLogo from "../BrandLogo";
import { confirmLeave, leaveNeedsAnswer, oneTimeTicketOpen } from "../leaveGuard";
import NavigationSearch from "../search/NavigationSearch";
import { fileSender } from "../../features/backups/fileSender";
import { fileTaker } from "../../features/backups/fileTaker";
import { lastSeen } from "../../features/backups/lastSeen";
import { indexLengths } from "../../features/data/indexLengths";
import { terminalSession } from "../../features/terminal/session";
import OverviewPage from "../../features/overview/OverviewPage";
import DatabasesPage from "../../features/postgres/DatabasesPage";
import { SectionPage } from "../../features/pages/Placeholders";
import { allKeys, type KeysPlace } from "../../features/redis/keysPlace";
import ChangePasswordDialog from "../../features/auth/ChangePasswordDialog";
import PasswordQuestion from "../../features/auth/PasswordQuestion";
import { displayText } from "../../text/displayText";
import ThemeToggle from "../ThemeToggle";
import { HealthReader, toLookAt, type HealthState } from "./HealthReader";
import { useNewRelease } from "./useNewRelease";
import PageLink from "./PageLink";
import PrimaryNav from "./PrimaryNav";

export type OAuthResult = "connected" | "failed";

type AppShellProps = {
  username: string;
  csrf: string;
  toolLinks: ToolLinks;
  expertTools?: ExpertToolsStatus;
  version?: string;
  signInBefore?: SignInBefore | null;
  oauthResult?: OAuthResult | null;
  onLogout: () => void;
  onPasswordChanged: (followers: PasswordFollowers) => void;
  loggingOut: boolean;
};

const emptyExpertTools: ExpertToolsStatus = {};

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

/** What is open on a page that shows a list. */
type Opened = { database?: string; username?: string; keys?: KeysPlace };

/** Pages that show a list and what was opened from it. Their own entry leads back to the list. */
const listPages: SectionId[] = ["postgres", "redis", "redis-keys"];

export default function AppShell({ username, csrf, toolLinks, expertTools = emptyExpertTools, version, signInBefore = null, oauthResult = null, onLogout, onPasswordChanged, loggingOut }: AppShellProps) {
  const [section, setSection] = useState<PageId>(() =>
    oauthResult ? "domain" : pageFromPath(window.location.pathname),
  );
  /** The trees of the menu whose pages are folded away. A page that opens unfolds its own. */
  const [folded, setFolded] = useState<TreeId[]>([]);
  const [oauthNotice, setOAuthNotice] = useState(oauthResult);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [drawerUsed, setDrawerUsed] = useState(false);
  const [ownerOpen, setOwnerOpen] = useState(false);
  /** Where it was opened, because the focus goes back there. */
  const [passwordOpen, setPasswordOpen] = useState<"menu" | "page" | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [focusDatabase, setFocusDatabase] = useState<string | null>(null);
  const [focusUsername, setFocusUsername] = useState<string | null>(null);
  const [focusArticle, setFocusArticle] = useState<string | null>(() =>
    section === "docs" ? entryArticle(window.history.state) : null,
  );
  const [focusPlace, setFocusPlace] = useState<string | null>(null);
  const [focusKeys, setFocusKeys] = useState<KeysPlace>(allKeys);
  const [shownPart, setShownPart] = useState<PagePart | null>(null);
  const [visit, setVisit] = useState(0);
  const [focusNonce, setFocusNonce] = useState(0);
  const [postgresCreateIntent, setPostgresCreateIntent] = useState(false);
  const [healthReader] = useState(() => new HealthReader());
  const health = useSyncExternalStore(healthReader.subscribe, healthReader.snapshot);
  const newVersion = displayText(useNewRelease(section));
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
  /**
   * What was open at each place of the history, so that Back returns to it. Names of projects stay in this map and go
   * with the page: the browser writes the entries of the history to its disk, and those hold the number of the place only.
   */
  const opened = useRef(new Map<number, Opened>());
  /** Set while a stopped Back or Forward is being undone; `then` runs once it is. */
  const undoing = useRef<{ then: (() => void) | null } | null>(null);

  useFocusTrap(drawerRef, drawerOpen, menuButtonRef);

  // What the pages keep between visits goes with the session.
  useEffect(
    () => () => {
      indexLengths.clear();
      terminalSession.forget();
      fileSender.forget();
      fileTaker.forget();
      lastSeen.forget();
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
    // A chosen database, user, article or part of a page takes focus itself, and so do Create and the terminal.
    if (focusDatabase || focusUsername || focusArticle || shownPart || postgresCreateIntent) {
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
  // eslint-disable-next-line react-hooks/exhaustive-deps -- only another page moves the focus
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
      const before = opened.current.get(historyIndex.current);
      setPostgresCreateIntent(false);
      setFocusDatabase(before?.database ?? null);
      setFocusUsername(before?.username ?? null);
      setFocusKeys(before?.keys ?? allKeys);
      setFocusNonce((n) => n + 1);
      setFocusArticle(entryArticle(event.state));
      setFocusPlace(null);
      setShownPart(null);
      setOAuthNotice(null);
      closeOverlays();
      setPasswordOpen(null);
      enter(pageFromPath(window.location.pathname));
    }
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  // eslint-disable-next-line react-hooks/exhaustive-deps -- what it calls only sets, and asks refs for what is shown
  }, []);

  useEffect(() => {
    healthReader.start();
    return () => healthReader.stop();
  }, [healthReader]);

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

  function closeOverlays() {
    setDrawerOpen(false);
    setSearchOpen(false);
    setOwnerOpen(false);
  }

  /** The page says what it shows, and with nothing that it shows its list. */
  function keepOpened(now: Opened) {
    opened.current.set(historyIndex.current, now);
  }

  function pushEntry(page: PageId, article: string | null = null) {
    historyIndex.current += 1;
    // What was ahead is gone.
    for (const place of opened.current.keys()) {
      if (place >= historyIndex.current) {
        opened.current.delete(place);
      }
    }
    window.history.pushState({ index: historyIndex.current, article }, "", pagePath(page));
  }

  function fold(tree: TreeId | null, away: boolean) {
    setFolded((now) => {
      const others = now.filter((one) => one !== tree);
      return tree && away ? [...others, tree] : others;
    });
  }

  function enter(page: PageId) {
    setSection(page);
    fold(treeOf(page), false);
  }

  function showPage(page: PageId, article: string | null = null) {
    if (window.location.pathname !== pagePath(page) || entryArticle(window.history.state) !== article) {
      pushEntry(page, article);
      if (window.scrollY > 0) {
        window.scrollTo(0, 0);
      }
    }
    enter(page);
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
        keepOpened({});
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
    setFocusKeys(allKeys);
    setShownPart(null);
    showPage(nextSection);
  }

  /** Opens a page at one of its parts. */
  function openPart(target: PagePart) {
    leave(() => {
      openSection(target.page, target.page);
      setShownPart(target);
      setFocusNonce((n) => n + 1);
    });
  }

  function openSettings(part: SettingsPart) {
    openPart({ page: "settings", part });
  }

  function openUpdates(part: UpdatesPart) {
    openPart({ page: "updates", part });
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
      setFocusKeys({ ...allKeys, level: prefix });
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

  const nav = <PrimaryNav section={section} folded={folded} newVersion={newVersion} onFold={fold} onSelect={go} />;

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
              <HealthButton
                state={health.state}
                count={toLookAt(health.findings)}
                onOpen={() => {
                  // Whoever presses it wants to know how it is now.
                  healthReader.refresh();
                  go("overview");
                }}
              />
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
                <div className="owner-dropdown" hidden={!ownerOpen}>
                  <div
                    role="menu"
                    aria-label={username}
                    aria-describedby={version ? "owner-version" : undefined}
                    onKeyDown={onOwnerMenuKeyDown}
                  >
                    <button
                      type="button"
                      role="menuitem"
                      tabIndex={-1}
                      onClick={() => {
                        setOwnerOpen(false);
                        leave(() => setPasswordOpen("menu"));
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
                  {version ? (
                    <p id="owner-version" className="owner-version">
                      Redgres {displayText(version)}
                      {newVersion ? `, ${newVersion} is out` : ""}
                    </p>
                  ) : null}
                </div>
              </div>
            </div>
          </header>
          <main ref={mainRef} className="workspace" tabIndex={-1}>
            {section === "overview" ? (
              <OverviewPage
                csrf={csrf}
                toolLinks={toolLinks}
                signInBefore={signInBefore}
                onChangePassword={() => setPasswordOpen("page")}
                onNavigate={go}
                onOpenSettings={openSettings}
                onOpenUpdates={openUpdates}
                onSelectArticle={selectArticle}
                statusComponents={health.components}
                findings={health.findings}
                statusError={health.error}
                statusLoading={health.loading}
                onRefreshStatus={healthReader.refresh}
              />
            ) : section === "postgres" ? (
              <DatabasesPage
                key={visit}
                csrf={csrf}
                focusDatabase={focusDatabase}
                focusNonce={focusNonce}
                openCreate={postgresCreateIntent}
                onCreateIntentConsumed={() => setPostgresCreateIntent(false)}
                onOpened={(name) => keepOpened(name ? { database: name } : {})}
                onOpenSettings={openSettings}
                onOpenUpdates={openUpdates}
                onNavigate={go}
                onSelectArticle={selectArticle}
              />
            ) : (
              <SectionPage
                username={username}
                key={`${section} ${visit}`}
                section={section}
                csrf={csrf}
                toolLinks={toolLinks}
                expertTools={expertTools}
                oauthResult={oauthNotice}
                onServicesChanged={healthReader.look}
                focusUsername={focusUsername}
                onOpenedUser={(name) => keepOpened(name ? { username: name } : {})}
                focusKeys={focusKeys}
                onOpenedKeys={(keys) => keepOpened({ keys })}
                onShowKeys={showKeys}
                focusArticle={focusArticle}
                focusPlace={focusPlace}
                focusNonce={focusNonce}
                onSelectArticle={selectArticle}
                onSelectDatabase={selectDatabase}
                onNavigate={go}
                shownPart={shownPart}
                onOpenSettings={openSettings}
                onOpenUpdates={openUpdates}
                onChangePassword={() => setPasswordOpen("page")}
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
          returnFocusRef={passwordOpen === "menu" ? ownerMenuRef : undefined}
          onClose={() => setPasswordOpen(null)}
          onSuccess={onPasswordChanged}
        />
      ) : null}
      <PasswordQuestion csrf={csrf} />
    </div>
  );
}

const healthWords: Record<HealthState, string> = {
  loading: "Checking",
  healthy: "Healthy",
  degraded: "Needs a look",
  unavailable: "No answer",
};

/** Its word is always there, because a finger gets no tooltip. */
function HealthButton({ state, count, onOpen }: { state: HealthState; count: number; onOpen: () => void }) {
  const word = state === "degraded" && count > 0 ? `${healthWords.degraded} (${count})` : healthWords[state];
  const spoken = state === "loading" ? "Checking health" : `Health: ${word}`;
  return (
    <>
      <button
        type="button"
        className={`topbar-health aggregate-health-${state}`}
        aria-label={`${spoken}. Open Overview`}
        onClick={onOpen}
      >
        <span className="health-mark" aria-hidden="true" />
        <span className="aggregate-health-copy">{word}</span>
      </button>
      {/* A change is read aloud wherever the reader is. Inside the button it would be a part of its name. */}
      <span className="visually-hidden" aria-live="polite">
        {spoken}
      </span>
    </>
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
