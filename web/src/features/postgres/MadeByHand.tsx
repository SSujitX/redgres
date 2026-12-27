import type { DatabaseDetails } from "../../api/postgres";
import CopyCommand from "../../components/CopyCommand";
import NameText from "../../components/NameText";
import { headingPlace } from "../docs/places";
import { takeOverCommand } from "./takeOver";

/** For a database that was not made here: what does not work with it, why, and the command that changes that. */
export default function MadeByHand({
  details,
  busy,
  onCheck,
  onSelectArticle,
}: {
  details: DatabaseDetails;
  /** The page asks PostgreSQL again. */
  busy: boolean;
  onCheck: () => void;
  onSelectArticle: (id: string, place?: string) => void;
}) {
  const owner = details.owner ?? "";
  const user = (
    <span className="identifier bidi-isolate">
      <NameText value={owner} />
    </span>
  );
  return (
    <section className="made-by-hand" aria-label="Made by hand">
      <p>
        This database was made by hand, and Redgres has no rights on its user {user}. So it cannot change the password,
        copy, restore or delete this database, and a download leaves it out.
        {details.size ? "" : " The database is also closed to Redgres, so its size and tables are not shown."} The backups
        on this server have it.
      </p>
      {details.can_take_over ? (
        <>
          <p>Run this as root on the server, and Redgres manages the user. Your application notices nothing.</p>
          <CopyCommand text={takeOverCommand(owner)} label="Copy the command that hands the user over" />
          <div className="made-by-hand-foot">
            <button type="button" className="text-button" disabled={busy} onClick={onCheck}>
              Check again
            </button>
            <button
              type="button"
              className="doc-link"
              onClick={() => onSelectArticle("postgres-databases", headingPlace("A database that was made by hand"))}
            >
              What the command does
            </button>
          </div>
        </>
      ) : (
        <p>
          The user has rights of an administrator, so Redgres does not take it over. Give the database{" "}
          <button
            type="button"
            className="doc-link"
            onClick={() => onSelectArticle("postgres-databases", headingPlace("A database that was made by hand"))}
          >
            a user of its own
          </button>{" "}
          first.
        </p>
      )}
    </section>
  );
}
