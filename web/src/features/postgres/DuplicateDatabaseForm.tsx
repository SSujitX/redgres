import { displayText } from "../../text/displayText";
import NewDatabaseDialog, { type NewDatabaseState } from "./NewDatabaseDialog";

type DuplicateDatabaseFormProps = NewDatabaseState & {
  source: string;
  connectionCount: number;
};

export default function DuplicateDatabaseForm({ source, connectionCount, ...state }: DuplicateDatabaseFormProps) {
  const name = <span className="identifier bidi-isolate">{displayText(source)}</span>;
  return (
    <NewDatabaseDialog
      {...state}
      title="Duplicate database"
      confirmLabel="Duplicate"
      databaseLabel="New database name"
      source={source}
      hint="Redgres generates the password and saves it in the encrypted vault."
      warning={
        <>
          Copying closes {closedConnections(connectionCount)} to {name}. Until the copy is complete, applications cannot
          use {name}. The copy gets its own user, who owns the project&rsquo;s tables in it. {name} itself does not
          change.
        </>
      }
    />
  );
}

/** Connections can open between the last count and the copy, so zero is not a promise. */
function closedConnections(count: number): string {
  if (count === 0) {
    return "any open connection";
  }
  return count === 1 ? "the 1 open connection" : `the ${count} open connections`;
}
