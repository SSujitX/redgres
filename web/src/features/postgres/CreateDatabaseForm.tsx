import NewDatabaseDialog, { type NewDatabaseState } from "./NewDatabaseDialog";

export default function CreateDatabaseForm(state: NewDatabaseState) {
  return (
    <NewDatabaseDialog
      {...state}
      title="Create database"
      confirmLabel="Create"
      databaseLabel="Database name"
      hint="Redgres generates the password and saves it in the encrypted vault. Only this user can connect to the database, with up to 20 connections at a time. You can change that number later."
    />
  );
}
