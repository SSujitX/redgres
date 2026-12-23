import type { SectionId, SettingsPart } from "../../nav";
import { useServerAccess } from "../postgres/useServerAccess";
import AccessSection from "../postgres/AccessSection";
import ChangeSwitches from "../system/ChangeSwitches";
import StoragePanel from "../system/StoragePanel";

type SettingsPageProps = {
  csrf: string;
  /** The part to show first, when another page led here. */
  part?: SettingsPart | null;
  focusNonce?: number;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onChangePassword: () => void;
};

/** Everything the owner can change about this server, in the order of the menu. */
export default function SettingsPage({ csrf, onNavigate, onSelectArticle, onChangePassword }: SettingsPageProps) {
  const access = useServerAccess();
  return (
    <article>
      <header className="page-header">
        <h1>Settings</h1>
      </header>
      <AccessSection csrf={csrf} access={access} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
      <ChangeSwitches csrf={csrf} />
      <StoragePanel csrf={csrf} refreshNonce={0} onSelectArticle={onSelectArticle} />
      <button type="button" className="text-button" onClick={onChangePassword}>
        Change password
      </button>
    </article>
  );
}
