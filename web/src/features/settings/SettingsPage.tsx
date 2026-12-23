import { useEffect, useLayoutEffect, useRef, type ReactNode, type RefObject } from "react";
import LoadProblem from "../../components/LoadProblem";
import type { SectionId, SettingsPart } from "../../nav";
import { useChangeSwitches } from "../data/useChangeSwitches";
import AccessSection from "../postgres/AccessSection";
import { useServerAccess } from "../postgres/useServerAccess";
import { useStorage } from "../system/useStorage";
import Missing from "./Missing";
import RecordLimits from "./RecordLimits";
import SettingRow from "./SettingRow";
import SwitchRows from "./SwitchRows";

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
export default function SettingsPage({
  csrf,
  part = null,
  focusNonce = 0,
  onNavigate,
  onSelectArticle,
  onChangePassword,
}: SettingsPageProps) {
  const access = useServerAccess();
  const changes = useChangeSwitches(csrf);
  const storage = useStorage();
  const pageRef = useRef<HTMLElement | null>(null);
  const arrived = [access.state, changes.switches, storage.storage].filter((answer) => answer !== null).length;
  useShownPart(pageRef, part, focusNonce, arrived);
  const missing = {
    switches: changes.failed,
    records: storage.storage === null && storage.error !== "",
    // It goes on asking by itself, and is patient: after a silence of ten seconds it gives up hope.
    access: access.state === null && (access.silent || (changes.failed && storage.error !== "")),
  };

  function loadMissing() {
    if (missing.switches) {
      changes.retry();
    }
    if (missing.records) {
      storage.readAgain();
    }
  }

  // The one that goes on asking got its answer, so the others will get theirs.
  const reached = access.state !== null;
  useEffect(() => {
    if (reached) {
      loadMissing();
    }
  }, [reached]);

  return (
    <article ref={pageRef} className="settings-page">
      <header className="page-header">
        <h1 tabIndex={-1}>Settings</h1>
        <p>
          Who may connect, what this console may change, and how much it keeps. Allowing more or keeping less takes your
          password.
        </p>
      </header>
      {changes.dialog}
      {missing.switches || missing.records || missing.access ? (
        <LoadProblem
          text={missing.switches && missing.records && missing.access ? "The settings could not be loaded." : "Some settings could not be loaded."}
          onRetry={loadMissing}
        />
      ) : null}
      <Part id="postgres" title="PostgreSQL">
        <ul className="setting-rows">
          <li>
            {missing.access ? (
              <Missing>Who may connect is not loaded.</Missing>
            ) : (
              <AccessSection csrf={csrf} access={access} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
            )}
          </li>
          <SwitchRows
            kinds={["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop"]}
            changes={changes}
          />
        </ul>
      </Part>
      <Part id="redis" title="Redis">
        <ul className="setting-rows">
          <SwitchRows kinds={["redis_key_edit", "redis_key_delete"]} changes={changes} />
        </ul>
      </Part>
      <Part id="records" title="Logs and records">
        {missing.records ? (
          <ul className="setting-rows">
            <li>
              <Missing>How much is kept is not loaded.</Missing>
            </li>
          </ul>
        ) : (
          <RecordLimits csrf={csrf} answer={storage} />
        )}
      </Part>
      <Part id="account" title="Your password">
        <ul className="setting-rows">
          <li>
            <SettingRow
              id="setting-password"
              about="Opens this console and, if it is turned on, the terminal. After a change you sign in again, and all API keys stop working."
              wide
            >
              <button
                type="button"
                className="text-button"
                aria-describedby="setting-password-about"
                onClick={onChangePassword}
              >
                Change password
              </button>
            </SettingRow>
          </li>
        </ul>
      </Part>
    </article>
  );
}

function partId(part: SettingsPart): string {
  return `settings-${part}`;
}

function Part({ id, title, children }: { id: SettingsPart; title: string; children: ReactNode }) {
  return (
    <section className="settings-part" aria-labelledby={partId(id)}>
      <h2 id={partId(id)} tabIndex={-1}>
        {title}
      </h2>
      <div>{children}</div>
    </section>
  );
}

/**
 * Brings the part that another page led to under the top bar and gives its heading the focus.
 * What loads above it later must not push it away, unless the owner has scrolled on.
 */
function useShownPart(
  pageRef: RefObject<HTMLElement | null>,
  part: SettingsPart | null,
  focusNonce: number,
  arrived: number,
) {
  const leftAt = useRef<number | null>(null);

  useEffect(() => {
    const heading = part ? pageRef.current?.querySelector<HTMLElement>(`#${partId(part)}`) : null;
    if (!heading) {
      leftAt.current = null;
      return;
    }
    heading.focus({ preventScroll: true });
    heading.scrollIntoView?.({ block: "start" });
    leftAt.current = window.scrollY;
  }, [pageRef, part, focusNonce]);

  useLayoutEffect(() => {
    if (part && leftAt.current === window.scrollY) {
      pageRef.current?.querySelector(`#${partId(part)}`)?.scrollIntoView?.({ block: "start" });
      leftAt.current = window.scrollY;
    }
    // Only an answer that arrives moves what is below it.
  }, [arrived]);
}
