import type { ExpertToolsStatus, ToolLinks } from "../../api/auth";
import type { StatusComponent } from "../../api/status";
import type { OAuthResult } from "../../components/shell/AppShell";
import type { PagePart, SectionId, SettingsPart, UpdatesPart } from "../../nav";
import type { PageId } from "../../route";
import ApiPage from "../api/ApiPage";
import AuditPage from "../audit/AuditPage";
import DocsPage from "../docs/DocsPage";
import DomainNetworkPage from "../domain/DomainNetworkPage";
import LogsPage from "../logs/LogsPage";
import SecurityOverview from "../postgres/SecurityOverview";
import AclUsersPage from "../redis/AclUsersPage";
import KeysPage from "../redis/KeysPage";
import PresetsPage from "../redis/PresetsPage";
import StatsPage from "../server/StatsPage";
import UpdatesPage from "../server/UpdatesPage";
import SettingsPage from "../settings/SettingsPage";
import ExpertToolsPage from "../system/ExpertToolsPage";
import SystemPage from "../system/SystemPage";
import TerminalPage from "../terminal/TerminalPage";

type PageProps = {
  section: Exclude<PageId, "overview" | "postgres">;
  csrf?: string;
  username?: string;
  toolLinks?: ToolLinks;
  expertTools?: ExpertToolsStatus;
  oauthResult?: OAuthResult | null;
  onStatus?: (components: StatusComponent[] | null, error: string) => void;
  focusUsername?: string | null;
  /** The group of Redis keys to start with. */
  focusKeys?: string;
  onShowKeys?: (prefix: string) => void;
  focusArticle?: string | null;
  /** The heading or command to show in the article. */
  focusPlace?: string | null;
  focusNonce?: number;
  onSelectArticle?: (id: string, place?: string) => void;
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
  onStatus,
  focusUsername = null,
  focusKeys = "",
  onShowKeys,
  focusArticle = null,
  focusPlace = null,
  focusNonce = 0,
  onSelectArticle = () => {},
  onBackToDocs = () => {},
  onNavigate = () => {},
  shownPart = null,
  onOpenSettings = () => {},
  onOpenUpdates = () => {},
  onChangePassword = () => {},
  onTryCommand,
}: PageProps) {
  if (section === "postgres-security") {
    return <SecurityOverview csrf={csrf} onNavigate={onNavigate} onOpenSettings={onOpenSettings} onSelectArticle={onSelectArticle} />;
  }

  if (section === "audit") {
    return <AuditPage onOpenSettings={onOpenSettings} />;
  }

  if (section === "redis-keys") {
    return <KeysPage csrf={csrf} start={focusKeys} />;
  }

  if (section === "redis") {
    return (
      <AclUsersPage
        csrf={csrf}
        focusUsername={focusUsername}
        focusNonce={focusNonce}
        onShowKeys={onShowKeys}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "redis-presets") {
    return <PresetsPage />;
  }

  if (section === "system") {
    return <SystemPage onStatus={onStatus} onOpenSettings={onOpenSettings} onSelectArticle={onSelectArticle} />;
  }

  if (section === "stats") {
    return <StatsPage csrf={csrf} onNavigate={onNavigate} onOpenUpdates={onOpenUpdates} onSelectArticle={onSelectArticle} />;
  }

  if (section === "updates") {
    return (
      <UpdatesPage
        csrf={csrf}
        part={shownPart?.page === "updates" ? shownPart.part : null}
        focusNonce={focusNonce}
        onNavigate={onNavigate}
        onSelectArticle={onSelectArticle}
      />
    );
  }

  if (section === "domain") {
    return <DomainNetworkPage csrf={csrf} oauthResult={oauthResult} />;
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
