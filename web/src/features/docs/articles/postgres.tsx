import { Cmd, DocLink, Example, H2, Lead, Term, Terms, Ui } from "../articleParts";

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
        same time. The password is saved in the encrypted vault, so you can see it again.
      </p>
      <H2>Open and connect</H2>
      <p>
        Choose a database in the list. Its password and, when the server has a public name, its URLs stand at the top. On
        a new installation the URLs are missing, because Redgres does not know which address your applications use.{" "}
        <DocLink to="postgres-connect" /> shows how to set it, with an example for each language.
      </p>
      <H2>See the password, or replace it</H2>
      <Terms>
        <Term name="Reveal">Shows the saved password. Nothing changes.</Term>
        <Term name="Rotate">
          Makes a new password and saves it. The old one stops working for new connections, so change it in every
          application that uses the database. You type the name of the database to confirm.
        </Term>
      </Terms>
      <H2>Duplicate a database</H2>
      <p>
        <Ui>Duplicate</Ui> makes a copy with another name and another user, for example to test a change. The connections
        to the original are ended first, because PostgreSQL cannot copy a database in use. Your application connects
        again by itself in most cases, but choose a quiet moment. Afterwards use <Ui>Reveal</Ui> on the copy to see its
        password.
      </p>
      <H2>Empty all tables</H2>
      <p>
        Open <Ui>Settings and data removal</Ui> and choose <Ui>Truncate</Ui>. It removes every row of every table. The
        tables, the user and the password stay. You type the name of the database and your Redgres password.
      </p>
      <H2>Delete a database</H2>
      <p>
        <Ui>Drop</Ui> stands in the same place. It deletes the database with everything in it. Redgres allows it only if
        there is a backup from the last 24 hours that passed its restore test and was copied to another server.
      </p>
      <p>
        If the backup is missing, make one and try again. The copy to another server has to be set up once:{" "}
        <DocLink to="backups" />.
      </p>
      <Cmd id="backup-run" />
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="This server does not allow it.">
          The switch for this kind of change is off. Turn it on under <Ui>System</Ui>, in <Ui>Changes to your data</Ui>.
        </Term>
        <Term name="The saved password no longer works">
          Somebody changed the password outside Redgres. Rotate it to save a new one, then update your application.
        </Term>
        <Term name="The password was changed but the vault could not be saved">
          The new password is lost and the old one is not valid any more. Rotate again.
        </Term>
        <Term name="PostgreSQL is still dropping this database">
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
        <Ui>Search rows</Ui> looks for a text in the table. You choose 25, 50, 100 or 200 rows for a page. Long values are
        cut in the table; <Ui>Open row</Ui>, at the start of a row, shows one row as a form with its values whole.
      </p>
      <H2>Allow changes first</H2>
      <p>
        Changing and deleting starts turned off. The first time you try, Redgres asks for your Redgres password to turn
        it on. The switches stand under <Ui>System</Ui>, in <Ui>Changes to your data</Ui>: <Ui>Change rows</Ui>,{" "}
        <Ui>Delete rows</Ui>, <Ui>Empty tables</Ui> and <Ui>Delete databases</Ui>, and two more for Redis. Turn off what
        you rarely need.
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
        <li>A value over 256 KiB can be neither shown whole nor changed.</li>
        <li>All changes of one save together may be 64 KiB.</li>
        <li>Views are not listed. Only real tables are.</li>
      </ul>
      <p>
        Redgres reads and writes as the project user, not as administrator. So the rules, triggers and rights of your
        database hold here too.
      </p>
      <H2>What can go wrong</H2>
      <Terms>
        <Term name="A row changed or was deleted since you loaded it">
          An application was faster. Nothing was saved. Choose <Ui>Refresh rows</Ui>, look again, and repeat your change.
        </Term>
        <Term name="Another session has locked this table">
          Some work on the table is not finished. Try again in a moment. If it stays, find out who holds it.
        </Term>
        <Term name="All PostgreSQL connections for this role are in use">
          Your application uses all 20 connections of its user. Try again, and use the pooled connection for the
          application.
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
        An application needs five things: host, port, database, user and password. The user and the password stand on the
        page of the database. This article says which host and port to take, and shows a working example for each
        language.
      </Lead>
      <H2>Where does the application run?</H2>
      <Terms>
        <Term name="On this server">
          The host is <code>127.0.0.1</code>. Nothing else is needed.
        </Term>
        <Term name="In a container on this server">
          In a container, <code>127.0.0.1</code> is the container itself. Start it with <code>--network host</code>, or
          with <code>network_mode: host</code> in a Compose file, and use <code>127.0.0.1</code>.
        </Term>
        <Term name="On another machine">
          PostgreSQL and PgBouncer do not answer to the outside in this version, also not under your domain. Use an SSH
          tunnel, as shown below.
        </Term>
      </Terms>
      <H2>Direct or pooled</H2>
      <Terms>
        <Term name="Pooled, port 6432">
          For web applications with many short requests. PgBouncer gives a request a connection only while its
          transaction runs, so 200 clients can share a few connections. Start with this one.
        </Term>
        <Term name="Direct, port 5432">
          For migrations, for psql and pgAdmin, for backups, and for long sessions. Also for what lasts longer than one
          transaction: <code>LISTEN</code>, <code>SET</code> for a session, session locks and temporary tables.
        </Term>
      </Terms>
      <p>
        A usual setup is pooled for the running application and direct for its migrations. If you installed without
        PgBouncer, use 5432 for everything.
      </p>
      <H2>Encryption</H2>
      <p>
        PgBouncer accepts encrypted connections only, and PostgreSQL offers encryption. Use{" "}
        <code>sslmode=require</code>. Until a domain is connected, both use a certificate the server made for itself. It
        encrypts, but a program that checks the name will refuse it. The examples below work with it.
      </p>
      <p>
        With a domain, both get a real certificate for the name <code>db.example.com</code>. They still answer on this
        server only. A program here, or one that comes through an SSH tunnel, can use <code>sslmode=verify-full</code>{" "}
        once the hosts file of its own machine sends that name to <code>127.0.0.1</code>.
      </p>
      <H2>Show the URLs in the console</H2>
      <p>
        Redgres shows a <Ui>Direct URL</Ui> and a <Ui>Pooled URL</Ui> once it knows the host for them. Set it once. The
        setting only changes what the console shows.
      </p>
      <Cmd id="files-public-host" />
      <p>
        The copied URL contains the real password. Put it into the settings of your application, not into its source
        code.
      </p>
      <H2>From another machine</H2>
      <p>
        An SSH tunnel makes the ports of the server appear on the other machine. Everything between is encrypted, and no
        port has to be opened. SERVER is the address of this server.
      </p>
      <Example title="On the other machine">
        ssh -N -L 5432:127.0.0.1:5432 -L 6432:127.0.0.1:6432 root@SERVER
      </Example>
      <p>
        While it runs, use <code>127.0.0.1</code> there as well. If port 5432 is taken on that machine, write{" "}
        <code>-L 15432:127.0.0.1:5432</code> and use 15432. For an application that runs day and night, let a service
        start the tunnel, with an SSH user of its own that may do nothing else.
      </p>
      <p>
        You can also open the ports yourself. That means changing <code>listen_addresses</code> and{" "}
        <code>pg_hba.conf</code> of PostgreSQL, <code>listen_addr</code> of PgBouncer, and the firewall. Redgres does not
        do this in this version and does not check it, so do it only if you know these files well.
      </p>
      <H2>Examples</H2>
      <p>
        Replace DATABASE and PROJECT_USER. The passwords Redgres makes need no special treatment in a URL. The examples
        for programs read the password from the environment variable <code>DB_PASSWORD</code>, so it does not stand in
        the code.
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
        <code>127.0.0.1</code>. Under the name of your domain, write <code>ssl: true</code>.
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
      <H2>If it does not connect</H2>
      <Terms>
        <Term name="Connection refused">
          Nothing answers at this host and port. You are on another machine without a tunnel, inside a container, or the
          service is down.
        </Term>
        <Term name="Password authentication failed">
          Wrong user or password. Use <Ui>Reveal</Ui> and compare. A rotated password has to be changed everywhere.
        </Term>
        <Term name="Permission denied for database">
          The user belongs to another database. Each user can open only its own.
        </Term>
        <Term name="Too many connections for role">
          The user holds 20 connections already. Use the pooled port, and a smaller pool in the application.
        </Term>
        <Term name="Self-signed certificate">
          The program checks the certificate of the server, and there is no domain yet. See{" "}
          <DocLink to="postgres-connect" at="Encryption">
            Encryption
          </DocLink>
          .
        </Term>
        <Term name="Prepared statement does not exist">
          The program uses prepared statements in a way the pooler does not support. Turn them off as in the examples,
          or use port 5432.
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
        PostgreSQL passwords are kept and can be shown again. Redis passwords are not: you see each one once.
      </Lead>
      <H2>PostgreSQL passwords</H2>
      <p>
        They are stored encrypted, in a database of its own called the vault. <Ui>Reveal</Ui> shows a saved password.{" "}
        <Ui>Rotate</Ui> replaces it, and the old one stops working, so update every application.
      </p>
      <Terms>
        <Term name="Saved">The vault has the password. Reveal works.</Term>
        <Term name="Not saved">
          The database was not made with Redgres, or its password was never saved here. Rotate makes a new one and saves
          it.
        </Term>
        <Term name="Not available">Redgres cannot read the vault just now. Look at System.</Term>
      </Terms>
      <H2>Redis passwords</H2>
      <p>
        Creating a user or rotating its password shows the password in that ticket only. Redis keeps a fingerprint of it,
        and Redgres keeps nothing. If the password is lost, rotate it.
      </p>
      <H2>Tickets</H2>
      <p>
        A ticket lives in the memory of this browser tab. Dismissing it, leaving the page or signing out clears it.
        Before you leave a ticket whose password is shown only once, Redgres asks whether you have copied it. Redgres
        never writes passwords to the storage of the browser.
      </p>
      <p>
        What you copy stays in the clipboard of your computer, outside Redgres. Copy something else afterwards if other
        people use the computer.
      </p>
      <H2>Change a password with a short pause</H2>
      <p>
        Rotating changes the password at once. Open connections go on, new ones need the new password. So the order is:
        have the settings of the application open, rotate, paste the new password, restart the application. The gap is as
        long as you need for that.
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
        The key that opens the vault is a file on this server, and no backup holds it. Without it the databases still
        work, but no saved password can be shown again. Keep a copy:{" "}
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
        The page <Ui>Security overview</Ui> shows who can reach which database and with what rights. It changes nothing.
        Look at it once a month, and after you worked with pgAdmin or psql.
      </Lead>
      <H2>The numbers at the top</H2>
      <Terms>
        <Term name="Databases">How many project databases Redgres manages.</Term>
        <Term name="Anyone can connect">
          Databases that every PostgreSQL user of this server may open. It should be 0. Databases made here are closed
          from the start.
        </Term>
        <Term name="Active connections">How many connections are open now.</Term>
        <Term name="Missing vault entries">
          Databases whose password Redgres does not know. Rotate the password to save a new one.
        </Term>
      </Terms>
      <H2>Rights of the owner</H2>
      <p>
        <Ui>Owner privileges</Ui> shows what the user of a database may do beyond it. A project user should have{" "}
        <Ui>Log in</Ui> and nothing else. <Ui>Superuser</Ui>, <Ui>Create databases</Ui>, <Ui>Create roles</Ui> and{" "}
        <Ui>Replicate</Ui> are too much for an application.
      </p>
      <H2>If a database is open to anyone</H2>
      <p>
        Take the right away in psql, and give it to the user of the project. Replace DATABASE and PROJECT_USER. Each line
        is one command and ends with a semicolon.
      </p>
      <Cmd id="postgres-shell" />
      <Example title="In psql">
        {`REVOKE CONNECT ON DATABASE "DATABASE" FROM PUBLIC;
GRANT CONNECT ON DATABASE "DATABASE" TO "PROJECT_USER";`}
      </Example>
      <p>
        <code>\q</code> leaves psql.
      </p>
      <H2>If an owner has too many rights</H2>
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
