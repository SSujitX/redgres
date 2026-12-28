import type { ExpertToolsStatus, ToolLinks } from "../../api/auth";
import type { OAuthResult } from "../../components/shell/AppShell";
import type { PagePart, SectionId, SettingsPart, UpdatesPart } from "../../nav";
import type { PageId } from "../../route";
import ApiPage from "../api/ApiPage";
import AuditPage from "../audit/AuditPage";
import BackupsPage from "../backups/BackupsPage";
import DocsPage from "../docs/DocsPage";
import DomainNetworkPage from "../domain/DomainNetworkPage";
import LogsPage from "../logs/LogsPage";
import ActivityPage from "../postgres/ActivityPage";
import { ExtensionsPage } from "../postgres/ExtensionsPage";
import SecurityOverview from "../postgres/SecurityOverview";
import AclUsersPage from "../redis/AclUsersPage";
import KeysPage from "../redis/KeysPage";
import { allKeys, type KeysPlace } from "../redis/keysPlace";
import PresetsPage from "../redis/PresetsPage";
import StatsPage from "../server/StatsPage";
import UpdatesPage from "../server/UpdatesPage";
import SettingsPage from "../settings/SettingsPage";
import ExpertToolsPage from "../system/ExpertToolsPage";
import TerminalPage from "../terminal/TerminalPage";

type PageProps = {
  section: Exclude<PageId, "overview" | "postgres">;
  csrf?: string;
  username?: string;
  toolLinks?: ToolLinks;
  expertTools?: ExpertToolsStatus;
  oauthResult?: OAuthResult | null;
  /** A page saw a service stop or come back, or did something to one. */
  onServicesChanged: () => void;
  focusUsername?: string | null;
  onOpenedUser?: (username: string | null) => void;
  /** What to start with in the Redis keys. */
  focusKeys?: KeysPlace;
  onOpenedKeys?: (place: KeysPlace) => void;
  onShowKeys?: (prefix: string) => void;
  focusArticle?: string | null;
  /** The heading or command to show in the article. */
  focusPlace?: string | null;
  focusNonce?: number;
  onSelectArticle?: (id: string, place?: string) => void;
  onSelectDatabase?: (name: string) => void;
  onBackToDocs?: () => void;
  onNavigate?: (id: SectionId) => void;
  /** The part of a page to show first, when another page led there. */
  shownPart?: PagePart | null;
  onOpenSettings?: (part: SettingsPart) => void;
  onOpenUpdates?: (part: UpdatesPart) => void;
  onChangePassword?: () => void;
  onTryCommand?: (text: string) => void;
};

export function SectionPage({
  section,
  csrf = "",
  username = "",
  toolLinks = {},
  expertTools = {},
  oauthResult = null,
  onServicesChanged,
  focusUsername = null,
  onOpenedUser,
  focusKeys = allKeys,
  onOpenedKeys,
  onShowKeys,
  focusArticle = null,
  focusPlace = null,
  focusNonce = 0,
  onSelectArticle = () => {},
  onSelectDatabase = () => {},
  onBackToDocs = () => {},
  onNavigate = () => {},
  shownPart = null,
  onOpenSettings = () => {},
  onOpenUpdates = () => {},
  onChangePassword = () => {},
  onTryCommand,
}: PageProps) {
  if (section === "postgres-activity") {
    return <ActivityPage csrf={csrf} onNavigate={onNavigate} onSelectArticle={onSelectArticle} onSelectDatabase={onSelectDatabase} />;
  }

  if (section === "postgres-security") {
    return <SecurityOverview onOpenSettings={onOpenSettings} onSelectArticle={onSelectArticle} />;
  }

  if (section === "postgres-extensions") {
    return (
      <ExtensionsPage
        csrf={csrf}
        onServicesChanged={onServicesChanged}
        onNavigate={onNavigate}
        onOpenUpdates={onOpenUpdates}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "audit") {
    return <AuditPage onOpenSettings={onOpenSettings} />;
  }

  if (section === "redis-keys") {
    return <KeysPage csrf={csrf} start={focusKeys} onOpened={onOpenedKeys} onNavigate={onNavigate} />;
  }

  if (section === "redis") {
    return (
      <AclUsersPage
        csrf={csrf}
        focusUsername={focusUsername}
        focusNonce={focusNonce}
        onOpened={onOpenedUser}
        onShowKeys={onShowKeys}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "redis-presets") {
    return <PresetsPage />;
  }

  if (section === "backups") {
    return (
      <BackupsPage
        csrf={csrf}
        onNavigate={onNavigate}
        onOpenUpdates={onOpenUpdates}
        onSelectArticle={onSelectArticle}
        onSelectDatabase={onSelectDatabase}
      />
    );
  }

  if (section === "stats") {
    return (
      <StatsPage
        csrf={csrf}
        onServicesChanged={onServicesChanged}
        onNavigate={onNavigate}
        onOpenSettings={onOpenSettings}
        onOpenUpdates={onOpenUpdates}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "updates") {
    return (
      <UpdatesPage
        csrf={csrf}
        part={shownPart?.page === "updates" ? shownPart.part : null}
        focusNonce={focusNonce}
        onServicesChanged={onServicesChanged}
        onNavigate={onNavigate}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "domain") {
    return <DomainNetworkPage csrf={csrf} oauthResult={oauthResult} onSelectArticle={onSelectArticle} />;
  }

  if (section === "logs") {
    return <LogsPage onOpenSettings={onOpenSettings} />;
  }

  if (section === "terminal") {
    return <TerminalPage csrf={csrf} username={username} onOpenDomain={() => onNavigate("domain")} />;
  }

  if (section === "api-keys" || section === "api-reference") {
    return <ApiPage csrf={csrf} view={section} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />;
  }

  if (section === "pgadmin" || section === "redis-insight") {
    return (
      <ExpertToolsPage
        tool={section === "pgadmin" ? "pgadmin" : "redisinsight"}
        csrf={csrf}
        toolLinks={toolLinks}
        expertTools={expertTools}
        onNavigate={onNavigate}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "settings") {
    return (
      <SettingsPage
        csrf={csrf}
        part={shownPart?.page === "settings" ? shownPart.part : null}
        focusNonce={focusNonce}
        onNavigate={onNavigate}
        onSelectArticle={onSelectArticle}
        onChangePassword={onChangePassword}
      />
    );
  }

  if (section === "docs") {
    return (
      <DocsPage
        focusArticle={focusArticle}
        focusPlace={focusPlace}
        focusNonce={focusNonce}
        onSelectArticle={onSelectArticle}
        onBack={onBackToDocs}
        onTryCommand={onTryCommand}
      />
    );
  }

  const exhaustive: never = section;
  return exhaustive;
}
