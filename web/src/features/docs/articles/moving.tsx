import { Cmd, DocLink, Example, H2, Lead, Term, Terms, Ui } from "../articleParts";
import { catalogOnly, countRowsSql, noViewsSql } from "../commands";

export function PostgresMoveIn() {
  return (
    <>
      <Lead>
        Your application has its data in a PostgreSQL somewhere else. This brings it here, with every table, index and
        number. The old database is only read, so you can try it as often as you like before you switch over.
      </Lead>
      <H2>Make a database for it</H2>
      <p>
        On the page <Ui>Databases</Ui> choose <Ui>Create database</Ui>. You need its password further down, and{" "}
        <Ui>Reveal</Ui> on the page of the database shows it again. For the first try take a name such as{" "}
        <code>shop_test</code>, and delete that database afterwards.
      </p>
      <p>
        PostgreSQL here must be as new as the old one, or newer. <Ui>Overview</Ui> names the version of this server. On
        the disk you need room for the dump and for the database.
      </p>
      <H2>Turn on its extensions</H2>
      <p>Ask the old database which extensions it uses. NAME is its name there.</p>
      <Example title="On the old server, as root">
        {`${catalogOnly} runuser -u postgres -- psql -X -d NAME -c "SELECT extname FROM pg_extension WHERE extname <> 'plpgsql'"`}
      </Example>
      <p>
        Turn each of them on for the new database, on the page <Ui>Extensions</Ui>. A project user may not do that, so
        it has to happen before the data comes. See <DocLink to="postgres-extensions" />.
      </p>
      <H2>Make the dump on the old server</H2>
      <Example title="On the old server, as root">
        {`(umask 077; runuser -u postgres -- pg_dump --format=custom --no-owner --no-privileges NAME > shop.dump)`}
      </Example>
      <p>
        If PostgreSQL runs there in a container, CONTAINER is its name, and USER is the administrator, often{" "}
        <code>postgres</code>.
      </p>
      <Example title="On the old server, with Docker">
        {`(umask 077; docker exec CONTAINER pg_dump -U USER --format=custom --no-owner --no-privileges NAME > shop.dump)`}
      </Example>
      <p>
        Your application can go on meanwhile. The dump holds the moment at which it began. The two last options leave
        out who owns what, because the users of the old server do not exist here. Then copy the file. SERVER is the
        address of this server.
      </p>
      <Example title="On the old server, copy it here">scp shop.dump root@SERVER:/root/shop.dump</Example>
      <H2>Fill the new database</H2>
      <p>
        These commands work as the user of the project. Do not restore as <code>postgres</code>: everything would then
        belong to <code>postgres</code>, and your application could not use its own tables.
      </p>
      <Cmd id="move-in-name" />
      <Cmd id="move-in-extensions" />
      <Cmd id="move-in-restore" />
      <H2>Compare the rows</H2>
      <p>Count here and on the old server. Both lists have to be the same.</p>
      <Cmd id="move-in-count" />
      <Example title="On the old server, as root">
        {`${catalogOnly} \\\n  runuser -u postgres -- psql -X -At -d NAME <<'SQL'\n${noViewsSql}\n${countRowsSql}\nSQL`}
      </Example>
      <p>
        If your application was writing in between, some numbers have grown there. On the day of the change it stands
        still, and then they have to be equal.
      </p>
      <H2>Switch your application over</H2>
      <ol>
        <li>Try it first. Fill a test database, and let a copy of your application use it.</li>
        <li>On the day, stop the application, so that nobody writes any more.</li>
        <li>
          Create the real database, turn on its extensions, make a new dump, and fill the database. Then compare the
          rows.
        </li>
        <li>
          Copy the URL of the new database and put it into the settings of your application.{" "}
          <DocLink to="postgres-connect" /> says which URL to take.
        </li>
        <li>Start the application and look at it. Until people write here again, you can go back to the old URL.</li>
        <li>
          Choose <Ui>Back up now</Ui> on the page <Ui>Backup and restore</Ui>. Keep the old database for some days. At
          the end delete the dump on both servers, and type <code>unset PGPASSWORD</code> here.
        </li>
      </ol>
      <H2>From a service such as Supabase, Neon or RDS</H2>
      <p>
        You cannot sign in to those servers, but this one can fetch the dump over the network. Take the name of the
        server, the database and the user from the connection URL that the service shows.
      </p>
      <Cmd id="move-in-get" />
      <Terms>
        <Term name="Supabase">
          Take the address of the <Ui>Session pooler</Ui> with port 5432, not the one with port 6543. The direct address
          works over IPv6 only.
        </Term>
        <Term name="Neon">
          Take the address without <code>-pooler</code> in it.
        </Term>
        <Term name="Amazon RDS">Let the address of this server in, in the security group of the database.</Term>
      </Terms>
      <p>
        The dump has the schema <code>public</code> only, because the others belong to the service. If you made schemas
        of your own, add <code>--schema=</code> with the name for each. Which extensions the database uses, the service
        shows in its console.
      </p>
      <p>
        Supabase keeps extensions in a schema of its own. If the restore says that something in <code>extensions</code>{" "}
        does not exist, move yours there. Replace EXTENSION, and write the last line once for each.
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">
        {`\\c "DATABASE"
CREATE SCHEMA extensions;
GRANT USAGE ON SCHEMA extensions TO "PROJECT_USER";
ALTER DATABASE "DATABASE" SET search_path = "$user", public, extensions;
ALTER EXTENSION "EXTENSION" SET SCHEMA extensions;`}
      </Example>
      <H2>From a .sql file</H2>
      <p>
        A file that you can read as text comes from <code>pg_dump</code> without a format. If you can, make a new dump
        as above, because it says more when something is wrong. Otherwise create the database, turn on its extensions,
        copy the file here, and name it in the first command. A file that ends with <code>.gz</code> has to be unpacked
        with <code>gunzip</code> first.
      </p>
      <Cmd id="move-in-name" />
      <Cmd id="move-in-sql" />
      <p>
        A file of <code>mysqldump</code> or of another kind of database does not work here.
      </p>
      <H2>What sorts differently</H2>
      <p>
        Databases that Redgres makes sort by the number of each letter, which PostgreSQL calls <code>C.UTF-8</code>. An
        update of the system can never change that order, which has damaged indexes elsewhere. But capitals come before
        small letters, and Ä after Z. If a list in your application should read like a dictionary, say so in the query,
        or for the column. Replace TABLE_NAME and COLUMN_NAME.
      </p>
      <Example title="In a query of your application">
        {`SELECT COLUMN_NAME FROM TABLE_NAME ORDER BY COLUMN_NAME COLLATE "en-x-icu";`}
      </Example>
      <Example title="For a column, as the user of the project">
        {`ALTER TABLE TABLE_NAME ALTER COLUMN COLUMN_NAME TYPE text COLLATE "en-x-icu";`}
      </Example>
      <p>
        The second one writes the indexes of the column again, and the table waits meanwhile. For German take{" "}
        <code>de-x-icu</code>. Comparing with <code>=</code>, and <code>lower</code> and <code>upper</code>, work as
        before.
      </p>
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="A type or function does not exist">
          It belongs to an extension that is not on in this database. Turn it on and run the command again.
        </Term>
        <Term name="Already exists">
          The database is not empty. It was filled before, or your application has already made its tables. Take a new
          one.
        </Term>
        <Term name="Role does not exist">
          A rule for single rows names a user of the old server. The user of the project owns the tables here, and such
          rules do not bind an owner. Add <code>|POLICY|ROW SECURITY</code> behind <code>EVENT TRIGGER</code> in the
          command, and it leaves them out.
        </Term>
        <Term name="Unsupported version in the file header">
          The old PostgreSQL is newer than the one here. It can only go to a server with the same version or a newer
          one.
        </Term>
        <Term name="Server version mismatch">
          The same, when this server fetches the dump: the other one has a newer PostgreSQL.
        </Term>
        <Term name="Permission denied to create extension, or must be superuser">
          Only an administrator can make this. The message names it. If your application needs it, an administrator has
          to add it by hand.
        </Term>
        <Term name="Temporary file size exceeds temp_file_limit">
          An index of a very large table needs more room to sort than one query may take here. Lift that limit for the
          user with the command below, and fill the database again.
        </Term>
      </Terms>
      <Cmd id="move-in-limit" />
    </>
  );
}

export function TableDeleted() {
  return (
    <>
      <Lead>
        Somebody deleted a table, or a migration did. The rest of the database has gone on since then and has to stay.
        So the backup comes back beside it, and only the one table moves over.
      </Lead>
      <H2>Do not make it worse</H2>
      <p>
        Leave the database as it is, and do not create the table again. If your application makes missing tables by
        itself when it starts, stop it. An empty new table would stand in the way.
      </p>
      <H2>Bring the backup back beside it</H2>
      <ol>
        <li>
          Open <Ui>Backup and restore</Ui>. Find the last backup from before the mistake and choose <Ui>Restore</Ui>.
        </li>
        <li>
          Choose the database, then <Ui>Beside the present database</Ui>. That makes a copy, for example{" "}
          <code>shop_from_20261225</code>, and your application does not notice it.
        </li>
        <li>
          Open the copy on the page <Ui>Databases</Ui> and look whether the table is there, with the rows that you
          expect. If not, take an older backup.
        </li>
      </ol>
      <H2>Take the table over</H2>
      <p>
        Run these on the server, one after the other in the same shell. The password they ask for is behind{" "}
        <Ui>Reveal</Ui> on the database.
      </p>
      <Cmd id="rows-name" />
      <Cmd id="table-back" />
      <p>
        If it ends with “temporary file size exceeds temp_file_limit”, the table has a very large index. The last
        command of <DocLink to="postgres-move-in" at="What can go wrong" /> lifts that limit.
      </p>
      <p>
        If the table was deleted with <code>CASCADE</code>, as most programs do, the links of other tables to it and the
        views that read it are gone too. Look at them first, then bring them back.
      </p>
      <Cmd id="table-links" />
      <Cmd id="table-links-add" />
      <p>Then count, and look at your application.</p>
      <Cmd id="rows-count" />
      <H2>If a foreign key stands in the way</H2>
      <p>
        The message says <code>violates foreign key constraint</code>, names the first row, and nothing was changed. The
        other tables have gone on since the backup, so one side now points to something that is gone.
      </p>
      <Terms>
        <Term name="When the table comes back">
          It names something that was deleted since the backup, for example an order of a customer who has closed the
          account. This command leaves such rows out:
        </Term>
      </Terms>
      <Cmd id="table-back-without" />
      <Terms>
        <Term name="When the links come back">
          Another table names one of the lost rows. Correct or delete that row there, and run{" "}
          <Ui>Bring back what went with the table</Ui> again. The views do not have to wait for that. This keeps only
          them, then run the same command:
        </Term>
      </Terms>
      <Example title="In the same shell">
        {`KEYS=$(grep '^ALTER TABLE ' <<<"$LINKS")
LINKS=$(grep -v '^ALTER TABLE ' <<<"$LINKS")`}
      </Example>
      <p>
        When the row is corrected, type <code>LINKS=$KEYS</code> and run it once more. That brings the foreign keys.
      </p>
      <H2>What is missing afterwards</H2>
      <ul>
        <li>Rows that were written between the backup and the mistake are lost.</li>
        <li>
          Changes to the structure since the backup, such as a new column, are not in the table. Run the migration of
          your application that made them once more.
        </li>
      </ul>
      <H2>Clean up</H2>
      <p>
        Type <code>unset PGPASSWORD</code>. When everything works, delete the copy on the page{" "}
        <Ui>Backup and restore</Ui>, under <Ui>Kept from a restore</Ui>. If only rows are missing and the table is still
        there, take the other way:{" "}
        <DocLink to="restore" at="Take back only some rows">
          Take back only some rows
        </DocLink>
        .
      </p>
    </>
  );
}
