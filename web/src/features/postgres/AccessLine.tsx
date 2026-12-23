import type { SettingsPart } from "../../nav";
import { headingPlace } from "../docs/places";
import AccessMark from "./AccessMark";
import type { ServerAccess } from "./useServerAccess";

type AccessLineProps = {
  access: ServerAccess;
  onOpenSettings: (part: SettingsPart) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** Whether other computers may connect, in one line. It is changed in Settings. */
export default function AccessLine({ access, onOpenSettings, onSelectArticle }: AccessLineProps) {
  const { state, silent } = access;
  if (state === null) {
    return silent ? (
      <p className="form-warning access-line" role="alert">
        Redgres could not find out whether other computers may connect. This page keeps asking.
      </p>
    ) : (
      <p className="access-line">
        <span className="visually-hidden">Loading who may connect.</span>
        <span className="loading-line" aria-hidden="true" />
      </p>
    );
  }
  return (
    <p className="access-line">
      <span className="access-state" role="status">
        Access from other computers: {state.available ? <AccessMark state={state} /> : "not managed by Redgres."}
      </span>{" "}
      {state.available ? (
        <button type="button" className="doc-link" onClick={() => onOpenSettings("postgres")}>
          Change in Settings
        </button>
      ) : (
        <button
          type="button"
          className="doc-link"
          onClick={() => onSelectArticle("postgres-connect", headingPlace("Open it by hand"))}
        >
          How to open it by hand
        </button>
      )}
    </p>
  );
}
