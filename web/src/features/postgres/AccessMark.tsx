import type { PostgresAccess } from "../../api/postgresAccess";
import Icon from "../../components/icons";
import { countSources, isEveryAddress } from "./addresses";

/** Whether other computers may connect, in the same words wherever it is said. */
export default function AccessMark({ state }: { state: PostgresAccess }) {
  if (state.applying) {
    return (
      <span className="access-applying">
        <Icon name="spinner" size={16} className="spinner" />
        Applying the change
      </span>
    );
  }
  if (!state.open) {
    return <span className="not-connected">Closed</span>;
  }
  if (isEveryAddress(state.sources)) {
    return <span className="answer-risk">Open to every address</span>;
  }
  return <span className="status-ok">Open to {countSources(state.sources)}</span>;
}
