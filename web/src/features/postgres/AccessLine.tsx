import type { SettingsPart } from "../../nav";
import AccessMark from "./AccessMark";
import ByHand from "./ByHand";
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
        <span aria-hidden="true">
          Access from other computers: <span className="loading-line" />
        </span>
      </p>
    );
  }
  return (
    <p className="access-line">
      <span role="status">
        Access from other computers:{" "}
        {state.available ? (
          <AccessMark state={state} />
        ) : (
          <span className="access-unmanaged">{state.open ? "open, " : ""}not managed by Redgres.</span>
        )}
      </span>{" "}
      {state.available ? (
        <button type="button" className="doc-link" onClick={() => onOpenSettings("postgres")}>
          Change in Settings
        </button>
      ) : (
        <ByHand open={state.open} onSelectArticle={onSelectArticle} />
      )}
    </p>
  );
}
