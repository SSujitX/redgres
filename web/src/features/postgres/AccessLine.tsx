import type { PostgresAccess } from "../../api/postgresAccess";
import type { SettingsPart } from "../../nav";
import AccessMark from "./AccessMark";
import ByHand from "./ByHand";
import type { ServerAccess } from "./useServerAccess";

type AccessLineProps = {
  access: ServerAccess;
  onOpenSettings: (part: SettingsPart) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** What the owner did not ask for. Settings has the reason. */
function note(state: PostgresAccess): string {
  if (state.closed_because) {
    return state.open ? "Redgres tried to close it by itself." : "Redgres closed it by itself.";
  }
  return state.not_renewed_since ? "Its rules are out of date." : "";
}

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
  const more = state.applying ? "" : note(state);
  return (
    <p className="access-line">
      <span role="status">
        Access from other computers:{" "}
        <span className="access-now">
          {state.available ? (
            <>
              <span className={more ? "sign-stays" : undefined}>
                <AccessMark state={state} />
                {more ? "." : ""}
              </span>
              {more ? ` ${more}` : ""}
            </>
          ) : (
            `${state.open ? "open, " : ""}not managed by Redgres.`
          )}
        </span>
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
