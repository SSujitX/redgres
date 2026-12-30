import { laravelLine } from "../../postgres/urlForm";
import { Case, Cmd, DocLink, Example, H2, Lead, On, PooledNeeds, Term, Terms, Ui } from "../articleParts";

export function PostgresDatabases() {
  return (
    <>
      <Lead>
        The Databases page lists the project databases you can manage. Open one to see how to connect to it, its tables
        and their rows. Databases that belong to PostgreSQL or to Redgres are left out.
      </Lead>
      <H2>Create a database</H2>
      <ol>
        <li>
          On <Ui>Databases</Ui> choose <Ui>Create database</Ui>.
        </li>
        <li>
          Enter a <Ui>Database name</Ui>: letters, numbers and underscores, at most 63. Redgres suggests a{" "}
          <Ui>Project user</Ui> such as <code>app_shop</code> for the database <code>shop</code>.
        </li>
        <li>Create it. Redgres makes a strong password and a ticket shows it.</li>
      </ol>
      <p>
        Only this user, and the administrator, can connect to the new database. The user may hold 20 connections at the
        same time, which you can change. The password is saved in the encrypted vault, so you can see it again.
      </p>
      <p>
        If the data is on another server now: <DocLink to="postgres-move-in" />.
      </p>
      <H2>Open and connect</H2>
      <p>
        Choose a database in the list. Its connection URLs stand at the top. They show stars in place of the password,
        and <Ui>Copy</Ui> puts in the real one. On a new installation they work for programs on this server.{" "}
        <DocLink to="postgres-connect" /> shows how to let other computers in, with an example for each language.
      </p>
      <H2>See the password, or replace it</H2>
      <Terms>
        <Term name="Reveal">
          Shows the saved password, after a check that PostgreSQL still accepts it. Nothing changes.
        </Term>
        <Term name="Rotate">
          Makes a new password and saves it, and changes nothing else. The old one stops working for new connections, so
          change it in every application that uses the database. Connections that are open already stay open; when the
          old password got into wrong hands, end them under <Ui>Activity</Ui>. You type the name of the database to
          confirm.
        </Term>
      </Terms>
      <H2>Duplicate a database</H2>
      <p>
        <Ui>Duplicate</Ui> makes a copy with another name and another user, for example to test a change. The
        connections to the original are ended first, because PostgreSQL cannot copy a database in use. Until the copy is
        complete, applications cannot use the original either. That takes seconds for a small database and minutes for a
        large one, so choose a quiet moment. Afterwards use <Ui>Reveal</Ui> on the copy to see its password.
      </p>
      <p>
        An application that connects again at once can come in just before the copy begins. Then nothing is copied, and
        Redgres says so. The same happens while a backup runs, or while somebody has the database open as administrator,
        in psql or pgAdmin. Redgres may not end such a connection. End it yourself, or wait, and try again.
      </p>
      <p>
        If a part of the database belongs to a user that was made by hand, nothing is copied either. Give it to the user
        of the database first, as{" "}
        <DocLink to="postgres-databases" at="Tables of another user">
          below
        </DocLink>
        .
      </p>
      <H2>How many connections it may use</H2>
      <p>
        The page of a database says how many connections its user holds, for example 7 of 20. When all are in use,
        PostgreSQL refuses the next one, and the application says <code>too many connections for role</code>. Open{" "}
        <Ui>Settings, extensions and data removal</Ui> and choose <Ui>Change</Ui> beside <Ui>Connections at most</Ui>.
        You can enter 2 to 500, or take the limit away.
      </p>
      <p>
        All databases share the connections of PostgreSQL: 200 on a server with 4 GB of memory or more, and 100 on a
        smaller one. So do not give one application nearly all of them. The pooled URL is the better way for many short
        requests, because there 1000 clients share a few connections. An application that uses it needs a limit of at
        least 10, because PgBouncer opens up to 8 connections for it. <PooledNeeds />
      </p>
      <Cmd id="postgres-connection-limit" />
      <H2>A database that was made by hand</H2>
      <p>
        Somebody made it in psql or pgAdmin. The list says <Ui>Made by hand</Ui>. PostgreSQL lets nobody change a user
        without a right on that user, and Redgres has it only for users that it made. So a new password, a copy, a
        restore, a download and deleting do not work, and the page <Ui>Activity</Ui> cannot end its connections. The
        backups on this server have the database.
      </p>
      <p>This command gives Redgres the right. It is the same one that it has on its own users.</p>
      <Cmd id="postgres-take-over" />
      <p>
        Then choose <Ui>Rotate</Ui>, because Redgres does not know the password yet, and put the new URL into your
        application. The next backup can be downloaded and restored with this database in it, so choose{" "}
        <Ui>Back up now</Ui> as well.
      </p>
      <p>
        If the user has rights of an administrator, Redgres would get them too, so the command refuses it. A database
        that belongs to <code>postgres</code> does not even stand in the list. Give such a database a user of its own,
        and then everything in it with the command below. Your application has to sign in as the new user afterwards.
      </p>
      <Cmd id="postgres-own-user" />
      <H2>Tables of another user</H2>
      <p>
        If you restored a dump as <code>postgres</code>, or made tables in pgAdmin, they belong to <code>postgres</code>
        . The application then says <code>permission denied for table</code>, and the page of the database names the
        owner beside each table. This gives them to the user of the database.
      </p>
      <Cmd id="postgres-give-owner" />
      <H2>Empty all tables</H2>
      <p>
        Open <Ui>Settings, extensions and data removal</Ui> and choose <Ui>Empty tables</Ui>. It removes every row of
        every table. The tables, the user and the password stay. PostgreSQL calls this TRUNCATE. You type the name of
        the database and your Redgres password.
      </p>
      <H2>Delete a database</H2>
      <p>
        <Ui>Delete database</Ui> stands in the same place. It deletes the database with everything in it. PostgreSQL
        calls this DROP DATABASE. Redgres allows it only if the last backup is from the last 24 hours, passed its
        restore test, and has left this server. So choose <Ui>Back up now</Ui> on the page <Ui>Backup and restore</Ui>,
        download the new backup or send it away with <Ui>Copy now</Ui>, then delete the database.
      </p>
      <p>
        If it was a mistake, the database can come back for 30 days:{" "}
        <DocLink to="restore" at="A database that was deleted">
          A database that was deleted
        </DocLink>
        .
      </p>
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="This server does not allow it.">
          The switch for this kind of change is off. Turn it on in <Ui>Settings</Ui>, under <Ui>PostgreSQL</Ui>.
        </Term>
        <Term name="The saved password is no longer the one that PostgreSQL has">
          Somebody changed the password outside Redgres, a backup brought an older one back, or a rotation with Redgres
          1.6.2 or older was cut off. Rotate it to save a new one, then update your application.
        </Term>
        <Term name="PostgreSQL did not answer in time, so the password may have been changed">
          Redgres saves a new password only together with the change in PostgreSQL, so <Ui>Reveal</Ui> shows the one
          that works. If it is not the one in your application, update the application.
        </Term>
        <Term name="PostgreSQL is still deleting this database">
          It is large or still in use. It finishes on its own. Load the page again after a while.
        </Term>
      </Terms>
    </>
  );
}

export function PostgresRows() {
  return (
    <>
      <Lead>
        Below an open database stand its tables. Choose one to see its rows, search them and correct them. This is for
        repairs by hand; for many rows or for your own SQL use pgAdmin.
      </Lead>
      <H2>Look at rows</H2>
      <p>
        <Ui>Search rows</Ui> looks for a text in the table. You choose 25, 50, 100 or 200 rows for a page. Long values
        are cut in the table; <Ui>Open row</Ui>, at the start of a row, shows one row as a form with its values whole.
      </p>
      <H2>Allow changes first</H2>
      <p>
        Changing and deleting starts turned off. The first time you try, Redgres asks for your Redgres password to turn
        it on. The switches stand in <Ui>Settings</Ui>, under <Ui>PostgreSQL</Ui>: <Ui>Change rows</Ui>,{" "}
        <Ui>Delete rows</Ui>, <Ui>Empty tables</Ui> and <Ui>Delete databases</Ui>. Turn off what you rarely need.
      </p>
      <H2>Change a value</H2>
      <ol>
        <li>Double-click a cell, or select it and type.</li>
        <li>Change more cells if you like. Nothing is saved yet; the bar below counts what waits.</li>
        <li>
          Choose <Ui>Review and save</Ui>. You see every old value next to the new one.
        </li>
        <li>Enter your Redgres password and save. Either all changes are saved or none.</li>
      </ol>
      <p>
        <Ui>Discard</Ui> throws the waiting changes away. Redgres keeps no copy of what you overwrite.
      </p>
      <H2>Add and delete rows</H2>
      <Terms>
        <Term name="Add row">
          Fills in a new row. A field you leave empty gets the value it names, such as the default of the column.
        </Term>
        <Term name="Delete rows">Tick the rows first. You type the name of the table and your Redgres password.</Term>
        <Term name="Empty table">Removes every row of this table. The table stays.</Term>
      </Terms>
      <H2>Limits</H2>
      <ul>
        <li>100 changed rows in one save, and 500 deleted rows at a time.</li>
        <li>A value over 256 KB can be neither shown whole nor changed.</li>
        <li>All changes of one save together may be 64 KB.</li>
        <li>Views are not listed. Only real tables are.</li>
      </ul>
      <p>
        Redgres reads and writes as the project user, not as administrator. So the rules, triggers and rights of your
        database hold here too.
      </p>
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="A row changed or was deleted since you loaded it">
          An application was faster. Nothing was saved. Choose <Ui>Refresh rows</Ui>, look again, and repeat your
          change.
        </Term>
        <Term name="Another session has locked this table">
          Some work on the table is not finished. Try again in a moment. If it stays, the page <Ui>Activity</Ui> shows
          who holds it. See <DocLink to="postgres-slow" />.
        </Term>
        <Term name="All connections that a user may hold are in use">
          Your application uses every connection that its user may have. Try again, use the pooled connection for the
          application, or{" "}
          <DocLink to="postgres-databases" at="How many connections it may use">
            allow it more
          </DocLink>
          . <PooledNeeds />
        </Term>
      </Terms>
      <Cmd id="postgres-blocked" />
    </>
  );
}

export function PostgresConnect() {
  return (
    <>
      <Lead>
        An application needs five things: host, port, database, user and password. A connection URL holds all five, and
        the page of the database has it ready to copy. This article says which URL to take, how to let another computer
        in, and shows a working example for each language.
      </Lead>
      <H2>Where does the application run?</H2>
      <Terms>
        <Term name="On this server">
          The host is <code>127.0.0.1</code>. Copy the URL, and nothing else is needed.
        </Term>
        <Term name="In a container on this server">
          In a container, <code>127.0.0.1</code> is the container itself. For PostgreSQL a container counts as another
          computer:{" "}
          <DocLink to="postgres-connect" at="Open access to other computers">
            open access
          </DocLink>{" "}
          for <code>172.16.0.0/12</code> and <code>192.168.0.0/16</code>, as it says there under “Containers on this
          server”. For Redis, containers use a Docker network, see{" "}
          <DocLink to="redis-connect" at="From a container on this server">
            From a container on this server
          </DocLink>
          .
        </Term>
        <Term name="On another computer">
          PostgreSQL does not answer there until you say so.{" "}
          <DocLink to="postgres-connect" at="Open access to other computers">
            Open access
          </DocLink>{" "}
          in the console, or use an{" "}
          <DocLink to="postgres-connect" at="Through an SSH tunnel">
            SSH tunnel
          </DocLink>
          , which opens no port.
        </Term>
      </Terms>
      <H2>Direct or pooled</H2>
      <Terms>
        <Term name="Pooled, port 6432">
          For web applications with many short requests. PgBouncer gives a request a connection only while its
          transaction runs, so many clients can share a few connections. Start with this one.{" "}
          <b>Laravel, other PHP, and Go with lib/pq, such as Gitea, need one more setting here.</b> Without it rows get
          lost or land in the wrong table, and no error says so:{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            PHP, Laravel and Go with lib/pq
          </DocLink>
          .
        </Term>
        <Term name="Direct, port 5432">
          For migrations, for psql and pgAdmin, for backups, and for long sessions. Also for what lasts longer than one
          transaction: <code>LISTEN</code>, <code>SET</code> for a session, session locks and temporary tables.
        </Term>
      </Terms>
      <p>
        <b>At the pooled port, leave nothing behind in a connection.</b> Most of what a program sets with{" "}
        <code>SET</code>, a temporary table and a lock of <code>pg_advisory_lock</code> stay in the connection to
        PostgreSQL. PgBouncer gives that one to the next request of the same website, which can then find the time
        limit, the table or the customer of somebody else there. The next request of your program may get another
        connection, without any of it. Inside a transaction use <code>SET LOCAL</code>,{" "}
        <code>CREATE TEMP TABLE … ON COMMIT DROP</code> and <code>pg_advisory_xact_lock</code>: they end with it. If you
        cannot change the program, give it the direct URL.
      </p>
      <p>
        A usual setup is pooled for the running application and direct for its migrations. Many finished applications
        migrate by themselves when they start. Look for a second setting for the direct URL, such as{" "}
        <code>DIRECT_DATABASE_URL</code> of Umami. If there is only one, give it the direct URL. If you installed
        without PgBouncer, use 5432 for everything.
      </p>
      <H2>PHP, Laravel and Go with lib/pq</H2>
      <p>
        At the pooled port these programs lose rows or mix up answers, often without an error. PgBouncer gives each
        transaction the connection that is free, and the way in which they prepare a statement does not fit that. One
        setting repairs it. At port 5432 they are right without it, but a user may hold only 20 connections there. The
        usual packages for Node.js, Rails, Java, .NET, Rust and Elixir need nothing like this, and neither do asyncpg
        for Python and pgx for Go. psycopg for Python loses nothing either, but older versions stop with an error at
        this port without <code>prepare_threshold=None</code>, as in the example below.
      </p>
      <Terms>
        <Term name="Laravel">
          With PHP older than 8.4, or with a libpq older than 17, a transaction with one insert is lost, and Laravel
          says that it worked. One with several statements stops with <code>SQLSTATE[25P02]</code>. Most servers have
          one of the two: <code>php -i</code> names both versions. Add the line below to the connection{" "}
          <code>pgsql</code> in <code>config/database.php</code>.
        </Term>
      </Terms>
      <Example title="Laravel, in config/database.php, in the connection pgsql">{laravelLine}</Example>
      <p>
        The line asks for the version of PHP, because the setting has a new name from 8.5 on. Other guides name{" "}
        <code>PDO::ATTR_EMULATE_PREPARES</code> for Laravel. It saves the rows too, but Laravel 12 and older then send
        true and false as numbers, and a boolean column refuses them.
      </p>
      <Terms>
        <Term name="PHP with PDO">
          The same happens with PDO alone, unless <code>PDO::ATTR_EMULATE_PREPARES</code> is <code>true</code>, as in
          the example for PHP below. <code>pg_query_params</code> needs nothing.
        </Term>
        <Term name="A finished program in PHP">
          If you do not change its files yourself, give it port 5432. In a container, for example, a line that you add
          to them is gone after the next update, and rows get lost again.
        </Term>
        <Term name="Go with lib/pq">
          Answers get mixed up, and rows land in the wrong table. The URL needs <code>binary_parameters=yes</code>,
          which the choice <Ui>Go with lib/pq</Ui> on the page of a database adds. You know this package by its
          messages, which begin with <code>pq:</code>.
        </Term>
        <Term name="Gitea">
          It uses lib/pq. In <code>app.ini</code>, below <code>[database]</code>, write the setting behind the name of
          the database: <code>NAME = gitea?binary_parameters=yes</code>. In a container this is{" "}
          <code>GITEA__database__NAME</code>.
        </Term>
        <Term name="Another finished program in Go">
          Grafana, Mattermost, Miniflux, Memos, listmonk, Gatus, Woodpecker, Semaphore, Shiori and Dex use lib/pq as
          well, and there are more. If a program takes a whole URL, give it the one for lib/pq. Grafana takes it as{" "}
          <code>GF_DATABASE_URL</code>, with <code>postgres://</code> at the beginning. If a program asks for each part
          by itself, look for a place for more parameters, such as <code>params</code> of listmonk. Without such a
          place, as in Dex, give it port 5432. If a program answers <code>unsupported startup parameter</code>, it uses
          pgx and takes <Ui>Most programs</Ui>.
        </Term>
        <Term name="Python with pg8000">It mixes up answers in the same way. Give it the direct URL.</Term>
        <Term name="Prepared statements switched off">
          Many guides say to switch them off behind PgBouncer. With sqlx for Rust, and with <code>describe_exec</code>{" "}
          of pgx, this is what mixes up the answers. Leave sqlx as it is by default. With pgx the default is right, and
          so is <code>exec</code>, as in the example below.
        </Term>
      </Terms>
      <p>
        <b>If such a program ran without its setting</b>, change it now, and restart everything that belongs to it, also
        the workers of a queue. Laravel wants <code>php artisan config:cache</code> again if you use that. Then look at
        the data from the day on which the program began to use port 6432: what is missing, and with Go also what stands
        in the wrong table. In <Ui>Logs</Ui>, under <Ui>Database server</Ui>, lines with <code>pdo_stmt_</code> come
        from PHP without the setting. What was lost is in no backup, because PostgreSQL never kept it.
      </p>
      <H2>Many websites on one server</H2>
      <p>
        The pooled port takes 1000 clients, and at most 400 for one database. Behind it each database gets a few
        connections to PostgreSQL, and its requests take turns. So 10 to 20 websites can share one server, and none of
        them takes everything.
      </p>
      <div className="doc-table-wrap">
        <table className="doc-table">
          <thead>
            <tr>
              <th scope="col">Connections to PostgreSQL</th>
              <th scope="col">Memory below 4 GB</th>
              <th scope="col">4 GB and more</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">Together</th>
              <td>100</td>
              <td>200</td>
            </tr>
            <tr>
              <th scope="row">Kept free for this console</th>
              <td>10</td>
              <td>10</td>
            </tr>
            <tr>
              <th scope="row">Kept free for root</th>
              <td>3</td>
              <td>3</td>
            </tr>
            <tr>
              <th scope="row">Left for websites</th>
              <td>87</td>
              <td>187</td>
            </tr>
            <tr>
              <th scope="row">One database, pooled</th>
              <td>5</td>
              <td>8</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        Let your programs keep their connections open where they can. Opening one is encryption and a password check, so
        a small server manages about 50 to 100 in a second, but thousands of queries over connections that stay. PHP
        opens one for each request, and so does Django while <code>CONN_MAX_AGE</code> is 0. That is fine for some dozen
        requests in a second, and too slow for hundreds.
      </p>
      <p>
        On port 5432 a user can hold 20 connections, and nothing shares them. A few programs that use it all the time
        leave less for the others.
      </p>
      <p>
        Two more limits protect the websites from each other. A transaction that was opened and then does nothing for 10
        minutes is ended, because it holds its connection and its locks. And the temporary files of one process of
        PostgreSQL may take a tenth of the disk. Each connection is a process, and a large query can use some more. So a
        website with many large queries at once can still fill the disk, and what it stores has no limit at all. Redgres
        warns you when less than a tenth of the disk is free. A project can lift the first limit for its user, with{" "}
        <code>ALTER ROLE CURRENT_USER SET idle_in_transaction_session_timeout = 0</code>. That counts for new
        connections, and on the pooled port after an hour at most, because PgBouncer goes on with the ones it has.
        Neither of the two ends a backup, or a restore in the console.
      </p>
      <p>
        You can change all of these numbers: those of PostgreSQL in <code>redgres-limits.conf</code>, in the folder{" "}
        <code>conf.d</code> of its settings, and those of PgBouncer in <code>/etc/pgbouncer/pgbouncer.ini</code>. An
        update leaves what you changed as it is. One website that needs more gets a line of its own there, below{" "}
        <code>[databases]</code>: <code>shop = host=127.0.0.1 port=5432 pool_size=16 max_db_connections=16</code>. The
        numbers of connections of PostgreSQL count after its next restart, and <Ui>Updates and clean-up</Ui> says when
        one waits for it. PgBouncer reads its file again without one:
      </p>
      <Cmd id="pgbouncer-reload" />
      <H2>Encryption</H2>
      <p>
        PgBouncer accepts encrypted connections only, and PostgreSQL offers encryption. Use <code>sslmode=require</code>
        . Until a domain is connected, both use a certificate the server made for itself. It encrypts, but a program
        that checks the name will refuse it. The examples below work with it.
      </p>
      <p>
        With a domain, both get a real certificate for the name <code>db.example.com</code>. A program that connects to
        this name can use <code>sslmode=verify-full</code> and is then sure that it reached your server. A domain alone
        lets nobody in: access stays closed until you open it.
      </p>
      <H2>The URLs in the console</H2>
      <p>
        Every database has a <Ui>Direct URL</Ui> and, with PgBouncer, a <Ui>Pooled URL</Ui>. While access is closed they
        name <code>127.0.0.1</code> and work for programs on this server. Once access is open they name the address of
        the server, or your domain, and work from the computers you let in.
      </p>
      <p>
        The copied URL contains the real password. Put it into the settings of your application, not into its source
        code. If the URLs of a database are missing, Redgres has no saved password for it. <Ui>Rotate</Ui> makes a new
        one.
      </p>
      <p>Some programs do not take the URL as it is:</p>
      <Terms>
        <Term name="Java">
          <code>jdbc:postgresql://127.0.0.1:6432/DATABASE?sslmode=require</code>, with user and password in settings of
          their own.
        </Term>
        <Term name=".NET with Npgsql">
          <code>
            Host=127.0.0.1;Port=6432;Database=DATABASE;Username=PROJECT_USER;Password=PASSWORD;SSL Mode=Require
          </code>
        </Term>
        <Term name="SQLAlchemy with asyncpg">
          <code>postgresql+asyncpg://</code> at the beginning, and <code>ssl=require</code> in place of{" "}
          <code>sslmode=require</code>.
        </Term>
        <Term name="Ecto">
          <code>ssl: [verify: :verify_none]</code> beside the <code>url</code>. It does not look at <code>sslmode</code>
          .
        </Term>
      </Terms>
      <p>
        Java and .NET write the whole URL with its password into their error, and so into the log. If that happened,{" "}
        <Ui>Rotate</Ui> it.
      </p>
      <H2>Node.js and Prisma</H2>
      <p>
        Everywhere else <code>sslmode=require</code> means: encrypt. The package <code>pg</code> of Node.js also checks
        the certificate, and refuses the one that the server made for itself. So the choice <Ui>Node.js with pg</Ui> on
        the page of a database adds <code>uselibpqcompat=true</code>, which gives the word its usual meaning. It is for
        this package and what is built on it, and not for everything that runs in Node.js.
      </p>
      <Terms>
        <Term name="pg from version 8.16 on">
          Choose <Ui>Node.js with pg</Ui>, also for Prisma 7 and 8, Sequelize, TypeORM, and Drizzle with <code>pg</code>
          . Some other packages around <code>pg</code> read the URL themselves. If one refuses it, or your{" "}
          <code>pg</code> is older, give it host, user and <code>ssl</code> one by one, as in the examples below.
        </Term>
        <Term name="The package postgres, and Bun">
          Choose <Ui>Most programs</Ui>, also for Drizzle with <code>postgres</code>, which is called postgres.js, too.
          They would send the additional word to the server, which refuses it.
        </Term>
        <Term name="Prisma up to version 6">
          Choose <Ui>Most programs</Ui>. It encrypts without a check of the certificate, as if{" "}
          <code>sslaccept=accept_invalid_certs</code> stood there. If <Ui>Overview</Ui> shows a PgBouncer older than
          1.24, add <code>&amp;pgbouncer=true</code> to the pooled URL.
        </Term>
      </Terms>
      <p>
        The URL encrypts with every choice, but it never proves that the server is yours. On this server and through a
        tunnel that does not matter. With a domain you can have the check. Use the name <code>db.example.com</code>,
        write <code>sslmode=verify-full</code> in place of <code>sslmode=require</code>, and leave{" "}
        <code>uselibpqcompat=true</code> out. Prisma does not know <code>verify-full</code> up to version 6, and in no
        version for migrations. It would check nothing and say nothing, so write{" "}
        <code>sslmode=require&amp;sslaccept=strict</code> there.
      </p>
      <H2>Open access to other computers</H2>
      <ol>
        <li>
          Go to <Ui>Settings</Ui> and choose <Ui>Open access</Ui>, under <Ui>PostgreSQL</Ui>.
        </li>
        <li>
          Check the <Ui>Address of this server</Ui>. It is what the connection URLs will name. With a domain it is
          already decided.
        </li>
        <li>
          Say who may connect. Enter the addresses of your other computers, one per line, or a network such as{" "}
          <code>10.0.0.0/8</code>. One press adds the address your browser comes from.
        </li>
        <li>
          Enter your Redgres password and confirm. PostgreSQL and PgBouncer restart, so every open connection breaks for
          some seconds.
        </li>
        <li>Copy the URL of the database again. It now names the address of the server.</li>
      </ol>
      <p>
        From other computers only project users can sign in, only to their own databases, and only encrypted. If the
        firewall of this server is on, Redgres adds its rules there. A firewall of your hosting company is out of its
        reach: let ports 5432 and 6432 through in its control panel as well.
      </p>
      <Terms>
        <Term name="A server with a fixed address">Enter this address. Nobody else gets as far as the password.</Term>
        <Term name="A computer at home">
          Its address can change after some days, and then it no longer gets through. An SSH tunnel does not mind.
        </Term>
        <Term name="A service that names no fixed address">
          Choose <Ui>Every address</Ui>. Anyone on the internet can then try to sign in, and only the passwords keep
          them out. The ones Redgres makes are long enough for that. One you set by hand may not be.
        </Term>
        <Term name="Containers on this server">
          They come from <code>172.16.0.0/12</code> and, once there are many, from <code>192.168.0.0/16</code>. Add
          both, with the button of this name, and use the address of the server as host. A container with{" "}
          <code>network_mode: host</code> is like a program on this server and uses <code>127.0.0.1</code> without
          opening anything. If the server itself stands in such a network, at home or in an office, the other computers
          there can then try a password as well.
        </Term>
        <Term name="IPv4 and IPv6">
          A computer can have an address of each kind, and it uses the one that fits the address of the server. Your
          browser may come over IPv6 while your program comes over IPv4. Add both if you are not sure.
        </Term>
      </Terms>
      <p>
        <Ui>Close access</Ui> in the same place takes all of it back. Programs on this server go on after the restart.
      </p>
      <H2>If Redgres closed access by itself</H2>
      <p>
        PostgreSQL has no rule against every administrator, so its rules name each one. Redgres renews them every hour.
        When it can no longer do that, it closes access, because a new administrator could sign in from outside. If
        PostgreSQL is only down for a moment, access stays open and Redgres tries again. Settings says which of the two
        it is.
      </p>
      <p>
        One reason is too many roles. Nobody needs thousands of them: someone who knows a password with the right to
        create roles has made them. Look at the newest ones first.
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">
        {`SELECT count(*) FROM pg_roles;
SELECT oid, rolname, rolsuper, rolcreaterole FROM pg_roles ORDER BY oid DESC LIMIT 20;`}
      </Example>
      <p>
        This deletes every role with the right to create roles from a number on. FIRST_OID is the <code>oid</code> of
        the first one you did not make. A role that owns something stays, and psql says so.
      </p>
      <Example title="In psql">
        {`SELECT format('DROP ROLE %I', rolname) FROM pg_roles
WHERE rolcreaterole AND NOT rolsuper AND oid >= FIRST_OID \\gexec`}
      </Example>
      <p>Then change the password that was used, and open access again.</p>
      <H2>Through an SSH tunnel</H2>
      <p>
        An SSH tunnel makes the ports of the server appear on the other computer. Everything between is encrypted, and
        no port has to be opened. SERVER is the address of this server.
      </p>
      <Example title="On the other computer">ssh -N -L 5432:127.0.0.1:5432 -L 6432:127.0.0.1:6432 root@SERVER</Example>
      <p>
        While it runs, use <code>127.0.0.1</code> there as well. If port 5432 is taken on that computer, write{" "}
        <code>-L 15432:127.0.0.1:5432</code> and use 15432. For an application that runs day and night, let a service
        start the tunnel, with an SSH user of its own that may do nothing else.
      </p>
      <H2>Open it by hand</H2>
      <p>
        Redgres opens and closes only a PostgreSQL that it installed itself. If you connected one that was there before,
        you change its settings. Let it listen on every address first. The second line should answer <code>on</code>,
        and the third names the file with the rules.
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">
        {`ALTER SYSTEM SET listen_addresses = '*';
SHOW ssl;
SHOW hba_file;`}
      </Example>
      <p>
        Add a line at the end of that file for each address that may connect. ADDRESS is the address of the other
        computer. <code>hostssl</code> accepts encrypted connections only.
      </p>
      <Example title="In pg_hba.conf">hostssl DATABASE PROJECT_USER ADDRESS/32 scram-sha-256</Example>
      <p>
        Restart PostgreSQL, and look whether the last column of the rules shows a mistake. Then let port 5432 through
        the firewall, for this address only.
      </p>
      <Cmd id="postgres-restart" />
      <Cmd id="postgres-access-rules" />
      <Cmd id="firewall-allow-from" />
      <p>
        PgBouncer has a line <code>listen_addr</code> in <code>/etc/pgbouncer/pgbouncer.ini</code>. Restart it after the
        change, and allow port 6432 too. At last tell Redgres the address, so that the connection URLs name it. This
        setting stands above everything else Redgres knows about the address, so leave it out on a server where the
        console opens access.
      </p>
      <Cmd id="files-public-host" />
      <H2>Close it by hand</H2>
      <p>
        Let PostgreSQL listen on this server only, and take the lines for other computers out of{" "}
        <code>pg_hba.conf</code>.
      </p>
      <Example title="In psql">ALTER SYSTEM SET listen_addresses = 'localhost';</Example>
      <p>
        For PgBouncer, write <code>listen_addr = 127.0.0.1</code> in <code>/etc/pgbouncer/pgbouncer.ini</code>. Then
        restart both, and look: ports 5432 and 6432 may only stand behind <code>127.0.0.1</code> or <code>[::1]</code>.
      </p>
      <Cmd id="postgres-restart" />
      <Cmd id="pgbouncer-restart" />
      <Cmd id="ports-redgres" />
      <p>Remove the rules for both ports from the firewall as well.</p>
      <H2>Examples</H2>
      <p>
        Replace DATABASE and PROJECT_USER, and on another computer <code>127.0.0.1</code> with the address of the
        server. The passwords Redgres makes need no special treatment in a URL. The examples for programs read the
        password from the environment variable <code>DB_PASSWORD</code>, so it does not stand in the code.
      </p>
      <Example title="psql, asks for the password">
        {'psql "host=127.0.0.1 port=5432 dbname=DATABASE user=PROJECT_USER sslmode=require"'}
      </Example>
      <Example title="Node.js with pg">
        {`import pg from "pg";

const pool = new pg.Pool({
  host: "127.0.0.1",
  port: 6432,
  database: "DATABASE",
  user: "PROJECT_USER",
  password: process.env.DB_PASSWORD,
  ssl: { rejectUnauthorized: false },
  max: 10,
});

const { rows } = await pool.query("SELECT now()");`}
      </Example>
      <p>
        <code>rejectUnauthorized: false</code> encrypts without checking the certificate. That is fine for{" "}
        <code>127.0.0.1</code>. Under the name of your domain, write <code>ssl: true</code>, which checks it. The same
        with one URL:{" "}
        <DocLink to="postgres-connect" at="Node.js and Prisma">
          Node.js and Prisma
        </DocLink>
        .
      </p>
      <Example title="Prisma 7, prisma.config.ts, for migrations">
        {`import "dotenv/config";
import { defineConfig, env } from "prisma/config";

export default defineConfig({
  schema: "prisma/schema.prisma",
  datasource: { url: env("DIRECT_URL") },
});`}
      </Example>
      <Example title="Prisma 7, the client">
        {`import { PrismaPg } from "@prisma/adapter-pg";
import { PrismaClient } from "./generated/prisma/client";

const adapter = new PrismaPg({
  host: "127.0.0.1",
  port: 6432,
  database: "DATABASE",
  user: "PROJECT_USER",
  password: process.env.DB_PASSWORD,
  ssl: { rejectUnauthorized: false },
});

export const prisma = new PrismaClient({ adapter });`}
      </Example>
      <p>
        Put the direct URL with port 5432 into <code>DIRECT_URL</code>. In Prisma 6 and earlier, <code>url</code> in the
        schema is the pooled URL and <code>directUrl</code> the direct one. The import path of the client is the{" "}
        <code>output</code> of your generator.
      </p>
      <p>
        <code>prisma migrate dev</code> wants to create a second database for a moment, which a project user may not do.
        Create one here for this purpose and name it as the shadow database, or use <code>prisma migrate deploy</code>,
        which does not need it.
      </p>
      <Example title="Python with psycopg 3">
        {`import os
import psycopg

with psycopg.connect(
    host="127.0.0.1",
    port=6432,
    dbname="DATABASE",
    user="PROJECT_USER",
    password=os.environ["DB_PASSWORD"],
    sslmode="require",
    prepare_threshold=None,
) as conn:
    print(conn.execute("SELECT now()").fetchone())`}
      </Example>
      <p>
        <code>prepare_threshold=None</code> turns off prepared statements, which can fail behind a pooler with older
        versions. For port 5432 leave it out.
      </p>
      <Example title="Go with pgx">
        {`package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(
		"host=127.0.0.1 port=6432 dbname=DATABASE " +
			"user=PROJECT_USER sslmode=require " +
			"default_query_exec_mode=exec")
	if err != nil {
		panic(err)
	}
	config.ConnConfig.Password = os.Getenv("DB_PASSWORD")
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		panic(err)
	}
	defer pool.Close()

	var now string
	if err := pool.QueryRow(ctx, "SELECT now()::text").Scan(&now); err != nil {
		panic(err)
	}
	fmt.Println(now)
}`}
      </Example>
      <p>
        With lib/pq in place of pgx, <code>binary_parameters=yes</code> has to stand in the URL:{" "}
        <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
          PHP, Laravel and Go with lib/pq
        </DocLink>
        .
      </p>
      <Example title="PHP with PDO">
        {`<?php
$dsn = 'pgsql:host=127.0.0.1;port=6432;'
    . 'dbname=DATABASE;sslmode=require';
$pdo = new PDO(
    $dsn,
    'PROJECT_USER',
    getenv('DB_PASSWORD'),
    [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_EMULATE_PREPARES => true,
    ]
);

echo $pdo->query('SELECT now()')->fetchColumn();`}
      </Example>
      <p>
        Leave the line with <code>ATTR_EMULATE_PREPARES</code> in. Without it rows get lost at port 6432, and no error
        says so. Laravel needs a line of its own:{" "}
        <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
          PHP, Laravel and Go with lib/pq
        </DocLink>
        .
      </p>
      <H2>If it does not connect</H2>
      <Terms>
        <Term name="Connection refused">
          Nothing answers at this host and port. Access is closed and you are on another computer, you are inside a
          container, or the service is down.
        </Term>
        <Term name="Timeout, no answer at all">
          A firewall holds the connection back. Look at the one of your hosting company first. Then see whether your
          address is among those that may connect. It may have changed.
        </Term>
        <Term name="No pg_hba.conf entry for host">
          PostgreSQL answers, but does not know your address, or the program does not encrypt. The message names the
          address you come from. Add it in <Ui>Settings</Ui>, and use <code>sslmode=require</code>. The address of a
          container changes, so add <Ui>Containers on this server</Ui> there.
        </Term>
        <Term name="Password authentication failed, SASL authentication failed, or no such user">
          Wrong user or password. The pooled port uses the last two. Use <Ui>Reveal</Ui> and compare. A rotated password
          has to be changed everywhere.
        </Term>
        <Term name="Permission denied for database">
          The user belongs to another database. Each user can open only its own.
        </Term>
        <Term name="Too many connections for role">
          The user holds as many connections as it may, 20 unless you changed that. Use the pooled port, and a smaller
          pool in the application, or{" "}
          <DocLink to="postgres-databases" at="How many connections it may use">
            allow it more
          </DocLink>
          . <PooledNeeds />
        </Term>
        <Term name="Permission denied for table">
          The table belongs to another user. See{" "}
          <DocLink to="postgres-databases" at="Tables of another user">
            Tables of another user
          </DocLink>
          .
        </Term>
        <Term name="Self-signed certificate">
          The program checks the certificate of the server, and there is no domain yet. For <code>pg</code> of Node.js
          choose <Ui>Node.js with pg</Ui> below the URLs of the database, and copy again. See{" "}
          <DocLink to="postgres-connect" at="Node.js and Prisma">
            Node.js and Prisma
          </DocLink>
          . For other programs see{" "}
          <DocLink to="postgres-connect" at="Encryption">
            Encryption
          </DocLink>
          .
        </Term>
        <Term name="Unsupported startup parameter, or unrecognized configuration parameter">
          If it names <code>uselibpqcompat</code> or <code>binary_parameters</code>, the URL was copied for another kind
          of program. Choose the right one below the URLs of the database, and copy it again.
        </Term>
        <Term name="SQLSTATE[25P02]: current transaction is aborted">
          An earlier statement of the same transaction failed. If the program is written in PHP and uses port 6432, a
          setting is missing, and it loses rows as well. See{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            PHP, Laravel and Go with lib/pq
          </DocLink>
          .
        </Term>
        <Term
          name={
            'Unnamed prepared statement does not exist, or bind message supplies 2 parameters, but prepared statement "" requires 1'
          }
        >
          The program uses lib/pq, or another package that mixes up its statements at the pooled port. Stop it, because
          it can write into the wrong table. Then give it its{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            setting
          </DocLink>{" "}
          or port 5432, and look at what it wrote.
        </Term>
        <Term name="Prepared statement does not exist, or prepared statement already exists">
          If its name begins with <code>pdo_stmt_</code>, the program is written in PHP, and it loses rows. It needs{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            one more setting
          </DocLink>
          . With other programs the pooler knows the prepared statements to which the driver gives a name. It does not
          know those that a program writes as SQL, with <code>PREPARE</code> and <code>EXECUTE</code>. Use port 5432 for
          those. Python with psycopg needs the line of the example. .NET with <code>Max Auto Prepare</code> needs{" "}
          <code>No Reset On Close=true</code>.
        </Term>
        <Term name="Cursor does not exist, or portal does not exist">
          Django reads with <code>.iterator()</code> through the pooled port. Write{" "}
          <code>{`"DISABLE_SERVER_SIDE_CURSORS": True`}</code> into <code>DATABASES</code>.
        </Term>
        <Term name="Unsupported jsonb version number">
          The program uses lib/pq and gives it JSON as bytes, which does not work with{" "}
          <code>binary_parameters=yes</code>. Give it the direct URL without that word.
        </Term>
        <Term name="Timed out trying to acquire a postgres advisory lock">
          The program migrated through the pooled port, and its lock stayed behind. On the page <Ui>Activity</Ui> choose{" "}
          <Ui>End connection</Ui> for the one that keeps the others waiting. Then let it migrate through port 5432.
        </Term>
        <Term name="Remaining connection slots are reserved, or too many clients already">
          Programs on port 5432 hold all connections. Let them use the pooled port. This console still gets in.{" "}
          <PooledNeeds />
        </Term>
        <Term name="Idle-in-transaction timeout">
          The program opened a transaction and did nothing for 10 minutes. It should commit before it waits for
          something else.
        </Term>
        <Term name="Temporary file size exceeds temp_file_limit">
          One query wanted to sort or join more than fits into a tenth of the disk. Mostly it needs an index or a
          condition. If it happens while you bring data in, see{" "}
          <DocLink to="postgres-move-in" at="What can go wrong">
            What can go wrong
          </DocLink>
          .
        </Term>
        <Term name="Out of shared memory">
          One website has taken all the room that PostgreSQL has for locks. See{" "}
          <DocLink to="postgres-slow" at="The room for locks is used up">
            The room for locks is used up
          </DocLink>
          .
        </Term>
      </Terms>
      <Cmd id="postgres-ready" />
      <Cmd id="postgres-connections" />
      <Cmd id="pgbouncer-pools" />
    </>
  );
}

export function Credentials() {
  return (
    <>
      <Lead>
        Redgres saves the passwords it makes for databases and for Redis users in an encrypted vault, and can show them
        again.
      </Lead>
      <H2>PostgreSQL passwords</H2>
      <p>
        They are stored encrypted, in a database of its own called the vault. <Ui>Reveal</Ui> shows a saved password.{" "}
        <Ui>Rotate</Ui> replaces it, and the old one stops working, so update every application.
      </p>
      <Terms>
        <Term name="Saved">
          The vault has a password. Reveal checks it with PostgreSQL before it shows it, so you do not get an old one.
        </Term>
        <Term name="Not saved">
          The database was made by hand, or its password was never saved here. Rotate makes a new one and saves it. For
          a database that was made by hand,{" "}
          <DocLink to="postgres-databases" at="A database that was made by hand">
            hand it over
          </DocLink>{" "}
          first.
        </Term>
        <Term name="Not available">Redgres cannot read the vault just now. Look at Overview.</Term>
      </Terms>
      <H2>Redis passwords</H2>
      <p>
        They lie in the same vault. On the page of a Redis user, <Ui>Copy</Ui> puts the whole URL into the clipboard,
        and <Ui>Reveal</Ui> shows the password. Redis itself keeps only a fingerprint. Redgres compares it before it
        shows a password, so you never get one that no longer works.
      </p>
      <p>
        Users that were made with Redgres 1.3.0 or older have no saved password. <Ui>Rotate</Ui> makes a new one and
        saves it, and the old one stops working. The same helps when somebody changed a password outside Redgres.
      </p>
      <p>
        If the vault does not answer while you create or rotate, or on a server with the console alone, the password
        cannot be saved. The ticket then says that it is shown once. If you lose it, rotate again.
      </p>
      <H2>Tickets</H2>
      <p>
        A ticket lives in the memory of this browser tab. Dismissing it, leaving the page or signing out clears it. If
        the password could not be saved, Redgres asks before you leave whether you have copied it. Redgres never writes
        passwords to the storage of the browser.
      </p>
      <p>
        What you copy stays in the clipboard of your computer, outside Redgres. Copy something else afterwards if other
        people use the computer.
      </p>
      <H2>Change a password with a short pause</H2>
      <p>
        Rotating changes the password at once. Open connections go on, new ones need the new password. So the order is:
        have the settings of the application open, rotate, paste the new password, restart the application. The gap is
        as long as you need for that.
      </p>
      <H2>If a password leaked</H2>
      <ol>
        <li>Rotate it now. This shuts out new connections with the old password.</li>
        <li>
          End the connections that are still open. Restarting PgBouncer ends those on port 6432, of every application.
          Then end what the user still holds on 5432.
        </li>
        <li>Look through the data and through the audit list for changes you did not make.</li>
      </ol>
      <Cmd id="pgbouncer-restart" />
      <Cmd id="postgres-terminate-user" />
      <H2>Do not lose the vault key</H2>
      <p>
        The key that opens the vault is a file on this server. Without it the databases and Redis still work, but no
        saved password can be shown again. A backup that you download has it as well, and so has a copy that Redgres
        sends away. If you have neither, keep a copy of the key:{" "}
        <DocLink to="files-settings" at="Keep the keys somewhere safe">
          Keep the keys somewhere safe
        </DocLink>
        .
      </p>
    </>
  );
}

export function PostgresSecurity() {
  return (
    <>
      <Lead>
        The page <Ui>Security overview</Ui> shows who can reach which database and with what rights. Look at it once a
        month, and after you worked with pgAdmin or psql. It only shows, and changes nothing.
      </Lead>
      <H2>Access from other computers</H2>
      <p>
        The first line says who gets as far as the password. <Ui>Change in Settings</Ui> leads to where you open and
        close access.
      </p>
      <Terms>
        <Term name="Closed">PostgreSQL answers programs on this server only. A new installation starts like this.</Term>
        <Term name="Open to 3 addresses">
          Project users can connect from there. Settings shows which addresses those are. Take out the ones you no
          longer need.
        </Term>
        <Term name="Open to every address">
          Anyone on the internet can try to sign in. Name single addresses instead as soon as you can.
        </Term>
      </Terms>
      <p>
        <DocLink to="postgres-connect" at="Open access to other computers">
          Open access to other computers
        </DocLink>{" "}
        goes through every step.
      </p>
      <H2>The numbers at the top</H2>
      <Terms>
        <Term name="Databases">How many project databases Redgres manages.</Term>
        <Term name="Anyone can connect">
          Databases that every PostgreSQL user of this server may open. It should be 0. Databases made here are closed
          from the start.
        </Term>
        <Term name="Open connections">How many connections are open now, also those that wait for the next query.</Term>
        <Term name="Missing vault entries">
          Databases whose password Redgres does not know. Rotate the password to save a new one.
        </Term>
      </Terms>
      <H2>Rights of the user</H2>
      <p>
        <Ui>User privileges</Ui> shows what the user of a database may do beyond it. A project user should have{" "}
        <Ui>Log in</Ui> and nothing else. <Ui>Superuser</Ui>, <Ui>Create databases</Ui>, <Ui>Create roles</Ui> and{" "}
        <Ui>Replicate</Ui> are too much for an application.
      </p>
      <H2>If a database is open to anyone</H2>
      <p>
        Take the right away in psql, and give it to the user of the project. Replace DATABASE and PROJECT_USER. Each
        line is one command and ends with a semicolon.
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">
        {`REVOKE CONNECT ON DATABASE "DATABASE" FROM PUBLIC;
GRANT CONNECT ON DATABASE "DATABASE" TO "PROJECT_USER";`}
      </Example>
      <p>
        <code>\q</code> leaves psql.
      </p>
      <H2>If a user has too many rights</H2>
      <p>
        Check first that no other program needs the right. Then take it away in psql, opened as above. Replace
        PROJECT_USER.
      </p>
      <Example title="In psql">
        {'ALTER ROLE "PROJECT_USER" NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION;'}
      </Example>
      <p>
        Never do this to <code>postgres</code> or <code>redgres_admin</code>: PostgreSQL and Redgres need theirs.
      </p>
      <H2>Protected</H2>
      <p>
        Entries marked <Ui>Protected</Ui> belong to PostgreSQL or Redgres. Redgres never changes them. You can protect
        more names with a setting, see <DocLink to="files-settings" />.
      </p>
    </>
  );
}

export function PostgresExtensions() {
  return (
    <>
      <Lead>
        An extension gives a database more kinds of values, functions and indexes: vectors for search by meaning, places
        on a map, text that ignores upper and lower case. The page <Ui>Extensions</Ui> has a fixed list of them. It
        installs one on the server, turns it on or off in each project database, and updates it there. Each of these
        steps asks for your Redgres password.
      </Lead>
      <H2>What is on the list</H2>
      <p>
        The list has five groups. Every row says what the extension is for, and in which of your databases it is on.
      </p>
      <Terms>
        <Term name="Search">
          Text that is nearly the same, words that sound alike, and pgvector, which finds the nearest vectors for search
          by meaning.
        </Term>
        <Term name="Maps and places">
          PostGIS for points, lines and areas on a map, and H3 for a grid of six-sided cells.
        </Term>
        <Term name="Kinds of values">
          What a column can hold: text that ignores upper and lower case, pairs of key and value, paths in a tree, IP
          addresses.
        </Term>
        <Term name="Indexes and speed">
          Indexes over several kinds of columns, HypoPG to try an index without building it, and pg_stat_statements,
          which counts what the page <Ui>Activity</Ui> shows as the slowest queries.
        </Term>
        <Term name="Tools for SQL">
          Functions for the SQL of an application: hashing and encrypting, rows turned into columns, random rows of a
          table.
        </Term>
      </Terms>
      <p>
        pgvector, PostGIS, H3, ip4r and HypoPG are packages of the PostgreSQL project, and the page installs them. The
        other 22 come with PostgreSQL itself: there is nothing to install, and you turn them on where you need them.
      </p>
      <p>
        The row of an installed one also names its version. <Ui>The newest for PostgreSQL 19</Ui> means that the package
        sources of this server had no newer one at the last look. A package is built for one version of PostgreSQL, and
        the page takes the one for yours, so what it installs fits the PostgreSQL that runs. An extension that comes
        with PostgreSQL has the version that belongs to it. If you built one yourself, the page knows nothing of newer
        ones.
      </p>
      <p>
        An API key that may read PostgreSQL sees the list and where each extension is on. No key can install one, turn
        one on or off, update one, or restart PostgreSQL.
      </p>
      <H2>Install one</H2>
      <ol>
        <li>
          Open <Ui>Extensions</Ui> in the menu, under PostgreSQL.
        </li>
        <li>
          A row that says <Ui>Not installed.</Ui> also says which version comes, for which PostgreSQL, how many packages
          it takes and how large they are. Choose <Ui>Install</Ui>.
        </li>
        <li>Enter your Redgres password. The page shows each step and what the server writes.</li>
      </ol>
      <p>
        Exactly the packages that the page counted are installed, from the package sources this server uses already. If
        something changed since the page looked, nothing is installed and the page looks again. Installing never
        restarts PostgreSQL, and no application loses its connection.
      </p>
      <p>
        After that the extension is on the server, and still off in every database. <Ui>Look again</Ui> asks the server
        and the package sources at once, for example after you installed a package in a shell. What is on the server
        counts, whoever put it there.
      </p>
      <H2>Turn it on in a database</H2>
      <p>
        Each database turns an extension on for itself. PostgreSQL calls this <code>CREATE EXTENSION</code>.
      </p>
      <ol>
        <li>
          Choose <Ui>Databases</Ui> in the row of the extension. Your project databases appear, each with on or off.
        </li>
        <li>
          Choose <Ui>Turn on</Ui> beside the database, and enter your Redgres password.
        </li>
      </ol>
      <p>
        Nothing that is in the database changes. The extension belongs to the administrator of PostgreSQL and stands in
        the schema <code>public</code>, where an application finds it without naming a schema. The user of the database
        works with its types and functions, and cannot remove or change the extension itself. That is done on this page.
      </p>
      <p>
        Only this one database gets it. A database that you create later starts without extensions. A copy made with{" "}
        <Ui>Duplicate</Ui> keeps those of the original, and a backup holds them. A database that is open on the page{" "}
        <Ui>Databases</Ui> lists what is on in it, under <Ui>Settings, extensions and data removal</Ui>.
      </p>
      <H2>Turn it off</H2>
      <p>
        Choose <Ui>Databases</Ui> in its row, then <Ui>Turn off</Ui> beside the database. That takes the extension out
        of this one database: its types and functions, and tables that the extension itself brought. PostgreSQL calls
        this <code>DROP EXTENSION</code>. Your own tables and their rows stay. When one of them was added to the
        extension with <code>ALTER EXTENSION</code>, it would go too, so Redgres refuses.
      </p>
      <p>
        While a column, an index, a view or a function of the database still uses the extension, PostgreSQL refuses and
        nothing changes. The output of the run names what is in the way. This command lists it beforehand:
      </p>
      <Cmd id="extension-uses" />
      <p>
        Change or remove those first, then turn it off again. A column of a kind that the extension brought holds data,
        and that data goes with the column. Look twice before you remove one.
      </p>
      <p>
        The package stays on the server, and Redgres removes none. If you want it gone, turn the extension off in every
        database first: a database that still has it on cannot be restored without it. Then find the package and remove
        it in a shell, for example with{" "}
        <On system="debian">
          <code>apt-get remove postgresql-19-pgvector</code>
        </On>
        <On system="rhel">
          <code>dnf remove pgvector_19</code>
        </On>
        , where 19 is your version of PostgreSQL.
      </p>
      <Cmd id="extension-package" />
      <H2>One that PostgreSQL loads when it starts</H2>
      <p>
        pg_stat_statements counts queries from the start of PostgreSQL on, so PostgreSQL has to load it then. It is the
        only one on the list that needs this. Its row says so, and offers <Ui>Restart PostgreSQL</Ui>.
      </p>
      <p>
        A restart means that all databases are away for some seconds, also through PgBouncer. Open connections break,
        work that was not committed is rolled back, and applications have to connect again. Choose a quiet moment.
      </p>
      <p>
        Redgres names the library in a settings file of its own, <code>redgres-preload.conf</code>, waits for a running
        backup to end, restarts PostgreSQL and asks it whether the library is loaded. If PostgreSQL does not start with
        it, Redgres goes back to what ran before and starts PostgreSQL again. After this one restart you turn
        pg_stat_statements on in a database like any other.
      </p>
      <p>
        The user of a database that has it on sees the text of its own statements. Of the other databases it sees how
        often statements ran and how long they took, and not what they say. Statements such as <code>CREATE ROLE</code>{" "}
        are not kept, because their text can hold a password.
      </p>
      <p>
        Once loaded, it counts whether a database has it on or not, which costs a little with every query. To take it
        out of the start again, turn it off in every database, delete the file and restart PostgreSQL:
      </p>
      <Cmd id="postgres-preload-remove" />
      <Cmd id="postgres-restart" />
      <p>
        Then choose <Ui>Look again</Ui> on the page.
      </p>
      <H2>When the page says no</H2>
      <Case see="The package sources of this server do not offer it">
        <p>Redgres installs only from the package sources this server uses already, and turns none on by itself.</p>
        <On system="rhel">
          <p>
            On AlmaLinux 9 this is PostGIS: it needs one library from the source CRB, which is off there. Turn it on,
            then choose <Ui>Look again</Ui>, and the row offers <Ui>Install</Ui>.
          </p>
          <Cmd id="extension-crb" />
        </On>
        <On system="debian">
          <p>
            On Ubuntu PostGIS needs the part <code>universe</code> of the package sources. It is on, unless somebody
            turned it off.
          </p>
        </On>
        <p>
          Otherwise look whether the package sources answer. This command names one that cannot be reached. Then choose{" "}
          <Ui>Look again</Ui>.
        </p>
        <Cmd id="health-updates-look" />
      </Case>
      <Case see="It needs the updates of this server first">
        <p>
          Installing it would also change packages that are here already. Mostly that is PostgreSQL, because the
          extension was built for a newer update of it, and PostgreSQL would restart on the way. This page never does
          that. Choose <Ui>Open updates</Ui> and install the updates on the page <Ui>Updates and clean-up</Ui>, which
          asks for the restart as always. Then the row offers <Ui>Install</Ui>. See <DocLink to="updates" />.
        </p>
      </Case>
      <Case see="The database has functions or types of its own in the schema public">
        <p>
          This can happen with PostGIS only. PostgreSQL runs the script of an extension with every right, and while it
          does, it looks for functions and operators in the schema that the extension goes into. PostGIS can only go
          into <code>public</code>, where the user of the database may write. A function planted there under the right
          name would run with every right over all databases of this server. A domain there can do the same, because its
          checks call functions. So Redgres refuses as soon as that schema holds a function, a procedure, an aggregate,
          an operator, a domain or a range type that belongs to a user without full rights, and changes nothing.
        </p>
        <p>
          In a new database turn PostGIS on before the application creates its functions and types, and the page does
          it. In this one, look at what is there. In psql, <code>\df public.*</code> lists the functions,{" "}
          <code>\do public.*</code> the operators, <code>\dD public.*</code> the domains with their checks, and{" "}
          <code>\dT public.*</code> all types. If you know every one of them and trust who wrote it, turn PostGIS on by
          hand. The page shows it as on afterwards.
        </p>
        <Cmd id="extension-by-hand" />
      </Case>
      <Case see="shared_preload_libraries was set by hand on this server">
        <p>
          Somebody set outside of Redgres which libraries PostgreSQL loads when it starts: in a settings file, or with{" "}
          <code>ALTER SYSTEM</code>. Redgres leaves that alone, because a wrong name there keeps PostgreSQL from
          starting. Add the library yourself. This command shows what runs now, and every line that sets it:
        </p>
        <Cmd id="postgres-preloaded" />
        <p>
          The last line counts. If it stands in a file that you wrote, add the name there, after a comma and inside the
          same quotes: <code>{"shared_preload_libraries = 'auto_explain,pg_stat_statements'"}</code>, where auto_explain
          stands for what was there. If it stands in <code>postgresql.auto.conf</code>, leave that file alone and set it
          in psql, with each library in quotes of its own. In one pair of quotes PostgreSQL takes both for a single name
          and does not start.
        </p>
        <Cmd id="postgres-shell" />
        <Example title="In psql">
          {"ALTER SYSTEM SET shared_preload_libraries = 'auto_explain', 'pg_stat_statements';"}
        </Example>
        <p>
          Then restart PostgreSQL, and choose <Ui>Look again</Ui> on the page. After that the row offers{" "}
          <Ui>Databases</Ui>.
        </p>
        <Cmd id="postgres-restart" />
      </Case>
      <Case see="This PostgreSQL was not set up by the Redgres installer">
        <p>
          Redgres was installed alone, beside a PostgreSQL that was there before. The page then shows the list and what
          is on, and changes nothing. Add extensions by hand, as under{" "}
          <DocLink to="postgres-extensions" at="What is not on the list">
            What is not on the list
          </DocLink>
          . The page shows what you added.
        </p>
      </Case>
      <H2>After an update</H2>
      <p>
        An update of the server can bring a newer package of an extension. The databases go on with the version they
        have. The row then says which of them still have an older one, and a database takes the new version only when
        you say so. PostgreSQL calls this <code>ALTER EXTENSION</code>.
      </p>
      <ol>
        <li>
          Your tables can hold values of an extension such as pgvector or PostGIS. Make sure that there is a backup from
          the last day on the page <Ui>Backup and restore</Ui>.
        </li>
        <li>
          Choose <Ui>Update to</Ui> with the new version in its row, or <Ui>Update in all databases</Ui> when there are
          several. Under <Ui>Databases</Ui> each has a button of its own.
        </li>
        <li>Enter your Redgres password. The page says how far it is and how it ended.</li>
      </ol>
      <p>
        Each database is updated for itself, as a whole or not at all. Your tables and rows stay. If something is in the
        way, that database keeps the version it has and goes on as before, and the page says why. An update mostly takes
        less than a second, and some seconds for PostGIS. Statements that need the extension wait until then.
      </p>
      <p>
        If the extension is a package of its own, such as pgvector, restart your application afterwards. A connection
        that was open before keeps the old program of the extension. Functions that the update brought or changed can
        fail in it, also ones that worked before. PgBouncer keeps such connections for up to an hour, even when your
        application has restarted. So if it uses port 6432, restart PgBouncer too, on the page{" "}
        <Ui>Updates and clean-up</Ui>.
      </p>
      <H2>When an update does not work</H2>
      <Case see="A view or a function uses a part that the update replaces">
        <p>
          PostgreSQL refuses, because the view would break. This happens with a view over{" "}
          <code>pg_stat_statements</code>, for example. The output of the run names it. In psql, <code>\d+ NAME</code>{" "}
          shows how a view is made, and <code>\sf NAME</code> a function. Keep that text, remove the view, update the
          extension, and make the view again.
        </p>
      </Case>
      <Case see="PostgreSQL could run functions of the project with full rights">
        <p>
          The script of an update runs with every right, and looks for functions and types beside the extension. Most
          extensions are taken to a safe place for that moment. PostGIS cannot be moved, so Redgres updates it only
          while the project has no function, operator or domain of its own in the same schema. A table of the extension
          that belongs to the user of the database or has a trigger is in the way too. If you know everything that is
          there and trust it, update it by hand, as below.
        </p>
      </Case>
      <Case see="No way leads from its version to the new one">
        <p>
          The new package has no script for a version that is very old. If no column, index or view uses the extension,
          turn it off in this database and on again: it comes back with the new version. Otherwise make a backup of the
          database and restore it. The restore makes the extension anew, and then your tables.
        </p>
      </Case>
      <Case see="PostgreSQL has to restart first">
        <p>
          An update brought a new PostgreSQL, and the one from before still runs. The new version of an extension can
          need the new PostgreSQL. Restart PostgreSQL on the page <Ui>Updates and clean-up</Ui> in a quiet moment, then
          update the extension.
        </p>
      </Case>
      <H2>Update by hand</H2>
      <p>
        This is for an extension that is not on the list, and for a database where the page says no although you trust
        what is in it.
      </p>
      <Cmd id="postgres-shell" />
      <p>
        This lists what has a newer version waiting in one database, by the name SQL has for it: pgvector is{" "}
        <code>vector</code> there. Replace DATABASE.
      </p>
      <Example title="In psql">
        {`\\c DATABASE
SELECT name, installed_version, default_version FROM pg_available_extensions WHERE installed_version <> default_version;`}
      </Example>
      <p>
        The script of an update runs with every right and also looks for functions and types in the schema{" "}
        <code>public</code>. So stop the application, look first at what is there with <code>\df public.*</code>,{" "}
        <code>\do public.*</code> and <code>\dD public.*</code>, and go on only where you trust all of it. Then name the
        extension:
      </p>
      <Example title="In psql, where you trust what is in public">{"ALTER EXTENSION vector UPDATE;"}</Example>
      <p>PostGIS has a function of its own instead:</p>
      <Example title="In psql, for PostGIS">{"SELECT postgis_extensions_upgrade();"}</Example>
      <p>
        Do this in every database that has the extension on. <code>\q</code> leaves psql.
      </p>
      <H2>What is not on the list</H2>
      <p>
        An extension is on the list when a package for it exists for PostgreSQL 17, 18 and 19 on every system Redgres
        runs on, when it gives a database no way to the files of the server, to the network or to other databases, and
        when backups and restores were tested with it. So some well-known ones are missing.
      </p>
      <Terms>
        <Term name="pg_cron">Works in one database of a server only, and a restore cannot bring it back.</Term>
        <Term name="TimescaleDB">
          Has no package for PostgreSQL 19 yet, and the packages of the PostgreSQL project hold only its Apache edition,
          without the parts that stand under the licence of its makers. Its tables come back only by hand:{" "}
          <DocLink to="restore-by-hand" at="A database with TimescaleDB">
            A database with TimescaleDB
          </DocLink>
          .
        </Term>
        <Term name="http, dblink, postgres_fdw, file_fdw, the untrusted languages">
          Everything that lets a database reach the files of the server, the network or other servers. With one of them
          the user of a database gets out of it.
        </Term>
      </Terms>
      <p>
        You can add each of them by hand, as root in a shell. Find the package and install it, then turn the extension
        on in the database. The second command runs the script of the extension with every right, so use it only in a
        database where you trust every function in the schema <code>public</code>.
      </p>
      <Cmd id="extension-package" />
      <Cmd id="extension-by-hand" />
      <p>
        The page lists such an extension under <Ui>Added by hand</Ui>, with its database. Redgres never changes it:
        turning it off and updating it stay work in psql. That is also true for the companions of PostGIS and H3, such
        as <code>postgis_raster</code> and <code>h3_postgis</code>. A restore on the page <Ui>Backup and restore</Ui>{" "}
        makes it again as long as the database that is there now has it. Otherwise the restore names it and changes
        nothing, and the database comes back by hand only: see <DocLink to="restore-by-hand" />.
      </p>
    </>
  );
}

export function PostgresSlow() {
  return (
    <>
      <Lead>
        When every page of a website suddenly takes long, one connection to PostgreSQL is often to blame. The page{" "}
        <Ui>Activity</Ui> shows which one, and stops it.
      </Lead>
      <p>
        Open <Ui>Activity</Ui> under PostgreSQL. The list <Ui>Right now</Ui> has what is wrong at this moment, the worst
        first. It renews itself every three seconds. As long as the pointer is on it, nothing in it moves.
      </p>
      <H2>One keeps the others waiting</H2>
      <p>
        A connection that changes a row or a table holds it until its transaction ends. Whoever wants to change the same
        waits, and so does everybody behind them. The first line of the list then says <b>Keeps 3 others waiting</b>,
        and those that wait stand below it.
      </p>
      <p>
        Look at the user, the program and the address, and you know who it is. If it is a person with a program such as
        DBeaver or psql, ask them to finish with COMMIT or ROLLBACK. If nobody answers, choose <Ui>End connection</Ui>.
        The others go on at once.
      </p>
      <Terms>
        <Term name="Cancel query">
          The program gets an error and stays connected. Everything that its open transaction has changed is undone,
          also by queries before this one. What was saved before stays.
        </Term>
        <Term name="End connection">
          The program loses its connection. Everything that its open transaction has changed is undone. What was saved
          before stays. Most websites connect again by themselves.
        </Term>
      </Terms>
      <p>
        Undoing takes time. After a query that has changed millions of rows it can take as long as the query did. Leave
        it alone then: a restart of PostgreSQL does not make it faster.
      </p>
      <p>
        The buttons are only there for connections of your projects. Those of an administrator, of a backup and of
        PostgreSQL itself have none, and neither has a website whose user was made by hand:{" "}
        <DocLink to="postgres-databases" at="A database that was made by hand">
          A database that was made by hand
        </DocLink>{" "}
        has the command that changes this. If an administrator is in the way, look up the process ID on the page and end
        it in a shell:
      </p>
      <Cmd id="postgres-terminate" />
      <p>
        A prepared transaction that nobody finished has no connection. List them, then type{" "}
        <code>ROLLBACK PREPARED</code> with its gid in the database that the list names.
      </p>
      <Cmd id="postgres-prepared" />
      <H2>A transaction was left open</H2>
      <p>
        <b>Transaction left open</b> means that a program began a transaction and does nothing in it. PostgreSQL calls
        this <code>idle in transaction</code>. It holds a connection, and everything it has changed, for as long as it
        is there. It also keeps PostgreSQL from clearing deleted rows in the whole database.
      </p>
      <p>
        End the connection. When it comes back, the program has a fault: it opens a transaction, then waits for
        something else, such as another website, or forgets to end it after an error. PostgreSQL ends such a transaction
        by itself after ten minutes. This makes it one minute for one user, from its next connection on:
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">{"ALTER ROLE app_shop SET idle_in_transaction_session_timeout = '1min';"}</Example>
      <H2>One query takes long</H2>
      <p>
        A report or an export may take minutes, and that is fine as long as nobody waits for it. If the same query
        stands there again and again, it mostly lacks an index: PostgreSQL reads the whole table to find a few rows.
      </p>
      <p>
        Ask PostgreSQL how it finds the rows. Put <code>EXPLAIN</code> before the query in psql or in pgAdmin. That does
        not run the query. <code>Seq Scan</code> on a large table means that it reads all of it. An index on the columns
        after <code>WHERE</code> helps then:
      </p>
      <Example title="In psql, while the website goes on">
        {"CREATE INDEX CONCURRENTLY ON orders (customer_id);"}
      </Example>
      <p>
        Text in quotes is missing in the queries of the page, because it can be a password or an address. The page shows{" "}
        <code>'…'</code> in its place. Put a value of your own there before you try the query.
      </p>
      <H2>All connections are used</H2>
      <p>
        PostgreSQL has a fixed number of connections. When they are used up, a website gets the error “too many
        connections” or “remaining connection slots are reserved”. <Ui>Connections</Ui> on the page shows which database
        has how many. Some are kept free for this console, so the page still works then.
      </p>
      <ol>
        <li>If many of them wait for the same one, end that one. The crowd goes away by itself.</li>
        <li>
          Let the application connect through port 6432. PgBouncer shares a few connections among many clients. See{" "}
          <DocLink to="postgres-connect" />. <PooledNeeds />
        </li>
        <li>
          Make the pool of the application smaller. Every process of an application has a pool of its own, so ten
          processes with ten connections are a hundred.
        </li>
      </ol>
      <p>In a hurry this ends all connections of one user. Its application connects again:</p>
      <Cmd id="postgres-terminate-user" />
      <H2>The room for locks is used up</H2>
      <p>
        PostgreSQL has room for a fixed number of locks. All databases share it, and there is no limit for one user.
        When one website has taken all of it, the others get the error “out of shared memory”, and nobody can sign in
        any more. The hint that comes with it names <code>max_locks_per_transaction</code>.
      </p>
      <p>
        From half of the room on, the page shows who holds many of them: <b>Holds 9,000 locks</b>. Choose{" "}
        <Ui>End connection</Ui>, and they are free again. Redgres keeps a connection of its own for this page, so it
        works also when there is no room left. If it gets no answer all the same, restart PostgreSQL on the page{" "}
        <Ui>Updates and clean-up</Ui>. That ends all connections.
      </p>
      <p>Then look at the application, or it takes them again. These need many locks:</p>
      <ul>
        <li>
          <code>pg_advisory_lock</code>, when the program does not give the locks back. They last as long as the
          connection. Those of <code>pg_advisory_xact_lock</code> end with the transaction.
        </li>
        <li>
          One transaction that makes, changes or deletes thousands of tables or partitions. Let it do fewer at once.
        </li>
        <li>A dump of a database with many thousands of tables. It needs one lock for each, until it is done.</li>
      </ul>
      <p>
        If your data needs that many, give PostgreSQL more room. The number counts from its next restart, on the page{" "}
        <Ui>Updates and clean-up</Ui>:
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">{"ALTER SYSTEM SET max_locks_per_transaction = 256;"}</Example>
      <H2>What takes the most time</H2>
      <p>
        A query that takes a hundredth of a second and runs a million times costs more than one slow report.{" "}
        <Ui>Queries that took the most time</Ui> adds that up. PostgreSQL counts only with pg_stat_statements, which you
        turn on on the page <Ui>Extensions</Ui>: see{" "}
        <DocLink to="postgres-extensions" at="One that PostgreSQL loads when it starts">
          One that PostgreSQL loads when it starts
        </DocLink>
        .
      </p>
      <p>
        Begin with the first line. With many runs, the application asks too often, and a cache helps: see{" "}
        <DocLink to="redis-connect" />. With a high average, look for an index.
      </p>
      <H2>Deleted rows take room</H2>
      <p>
        PostgreSQL does not remove a row at once when it is deleted or changed. It clears them later by itself, and
        calls that vacuum. <Ui>Largest tables</Ui> says so when that has not happened for long: the table grows, and
        reading it takes longer.
      </p>
      <p>
        Mostly something keeps PostgreSQL from it. Look for a transaction that was left open and end it, then wait a few
        minutes. If the number does not fall, clear the table yourself:
      </p>
      <Cmd id="postgres-vacuum" />
      <p>The room is used again for new rows. The disk does not get it back.</p>
      <H2>The page does not show everything</H2>
      <p>
        PostgreSQL shows what others do only to users with a right for it. The installer and every update give it to
        Redgres. If the page says that something is missing, install the same version once more. Your data and settings
        stay, and PostgreSQL does not restart:
      </p>
      <Cmd id="update-repair" />
      <p>If you installed Redgres alone, beside a PostgreSQL that was there before, give it the right yourself:</p>
      <Cmd id="postgres-activity-rights" />
      <p>
        The second command is for the list of the slowest queries. It needs pg_stat_statements to be loaded already:
      </p>
      <Cmd id="postgres-activity-counters" />
    </>
  );
}
