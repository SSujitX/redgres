import { useContext, useDeferredValue, useState } from "react";
import { useServerSystem } from "../../../serverSystem";
import CommandLine from "../CommandLine";
import { commandGroups, filterCommands } from "../commands";
import {
  Case,
  Cmd,
  DatabaseFiles,
  DocLink,
  DocsContext,
  Example,
  H2,
  Headings,
  Lead,
  On,
  PooledNeeds,
  Term,
  Terms,
  Ui,
} from "../articleParts";

export function Troubleshooting() {
  return (
    <>
      <Lead>
        Find what you see, then follow the steps. If you do not know where to start, begin with the four commands of the
        first part. They only read.
      </Lead>
      <H2>Start here</H2>
      <Cmd id="services-list" />
      <Cmd id="services-containers" />
      <Cmd id="health-disk" />
      <Cmd id="health-memory" />
      <p>
        A full disk stops everything at once, so look at it early. If one service is down, <DocLink to="services" />{" "}
        says how to start it. <DocLink to="logs" /> says where the reason stands.
      </p>
      <H2>The console</H2>
      <Case see="The address with port 8989 does not open">
        <p>
          It answers only the internet address you installed from, and yours may have changed since then. Once you have
          signed in at your domain, or closed it yourself, it stays closed. On a server installed with 1.3.0 or older it
          closed 30 minutes after the start. Use SSH instead:
        </p>
        <Example title="On your own computer, then open http://127.0.0.1:8790">
          ssh -L 8790:127.0.0.1:8790 root@SERVER
        </Example>
      </Case>
      <Case see="SSH cannot use port 8790">
        <p>
          It says <code>cannot listen to port: 8790</code> or <code>bind [127.0.0.1]:8790</code> with a reason.
          Something on your own computer holds that port, often Windows itself. Put another number in front, and open
          the console with that number:
        </p>
        <Example title="On your own computer, then open http://127.0.0.1:18790">
          ssh -L 18790:127.0.0.1:8790 root@SERVER
        </Example>
      </Case>
      <Case see="The link to create my account does not work">
        <p>
          It works once and for 30 minutes. If you have an account already, sign in. If not, make a new link:{" "}
          <DocLink to="first-steps" at="If the link does not work">
            If the link does not work
          </DocLink>
          .
        </p>
      </Case>
      <Case see="The console does not open on my domain">
        <ol>
          <li>Open it through SSH as above. If that fails too, the console itself is down: read its log.</li>
          <li>If it works through SSH, the tunnel is the reason. Look at its status and its log.</li>
          <li>
            If Cloudflare shows a page that you have no access, your e-mail address is not allowed. Add it under{" "}
            <Ui>Domain &amp; Network</Ui>.
          </li>
        </ol>
        <Cmd id="redgres-status" />
        <Cmd id="logs-redgres" />
        <Cmd id="logs-tunnel" />
      </Case>
      <Case see="“Invalid username or password.”">
        <p>
          The user name is <code>admin</code>, unless somebody made another. After five wrong attempts you have to wait,
          up to 15 minutes. Forgotten passwords:{" "}
          <DocLink to="your-account" at="If you forgot the password">
            If you forgot the password
          </DocLink>
          .
        </p>
      </Case>
      <Case see="“This code does not fit.”">
        <p>
          Wait for the next code of your app. If none fits, the clock of your phone or of the server is wrong:{" "}
          <DocLink to="your-account" at="If a code does not fit">
            If a code does not fit
          </DocLink>
          . Without your phone, take a recovery code:{" "}
          <DocLink to="your-account" at="If your phone is gone">
            If your phone is gone
          </DocLink>
          .
        </p>
      </Case>
      <Case see="“The server cannot write its own records”">
        <p>
          Its disk is full, most often, so the console cannot remember that you signed in. Make room as root, then sign
          in again:{" "}
          <DocLink to="disk-space" at="If the disk is full">
            If the disk is full
          </DocLink>
          .
        </p>
      </Case>
      <Case see="I am signed out again and again">
        <p>
          Only one session exists at a time, so signing in elsewhere ends this one, and the sign-in page then says from
          where. In Safari the sign-in does not hold on <code>http://127.0.0.1:8790</code>; take Chrome, Edge or
          Firefox. If neither fits, change your password.
        </p>
      </Case>
      <Case see="The console does not start after I changed a setting">
        <p>The log names the setting that is wrong. Correct it, or put your copy back if you made one.</p>
        <Cmd id="logs-redgres-hour" />
        <Cmd id="files-env-edit" />
        <Cmd id="files-env-restore" />
      </Case>
      <H2>PostgreSQL</H2>
      <Case see="PostgreSQL is Unavailable">
        <p>See whether it is online. If it is down, its log says why. Often the disk is full or a setting is wrong.</p>
        <Cmd id="postgres-clusters" />
        <Cmd id="logs-postgres" />
        <Cmd id="postgres-start" />
        <p>
          Never run <code>pg_dropcluster</code> or <code>initdb</code> to repair a failed start. The first deletes every
          database.
        </p>
      </Case>
      <Case see="An application says “too many connections” or “remaining connection slots”">
        <p>
          The page <Ui>Activity</Ui> shows who holds them, and works also then. Let the application use port 6432, and
          make its own pool smaller. See{" "}
          <DocLink to="postgres-slow" at="All connections are used">
            All connections are used
          </DocLink>
          . If the message names a role, only the limit of that user is reached, and you can{" "}
          <DocLink to="postgres-databases" at="How many connections it may use">
            raise it
          </DocLink>
          . <PooledNeeds />
        </p>
        <Cmd id="postgres-connection-limit" />
        <Cmd id="postgres-terminate" />
      </Case>
      <Case see="An application says “out of shared memory”">
        <p>
          One website has taken all the room that PostgreSQL has for locks. The page <Ui>Activity</Ui> shows which one,
          works also then, and ends its connections. See{" "}
          <DocLink to="postgres-slow" at="The room for locks is used up">
            The room for locks is used up
          </DocLink>
          .
        </p>
      </Case>
      <Case see="Everything that uses the database is slow">
        <p>
          The page <Ui>Activity</Ui> shows what runs, who keeps others waiting, and stops it. See{" "}
          <DocLink to="postgres-slow" />. The same in a shell:
        </p>
        <Cmd id="postgres-running" />
        <Cmd id="postgres-cancel" />
        <Cmd id="health-load" />
      </Case>
      <Case see="“The saved password of … no longer works.” or “… is no longer the one that PostgreSQL has”">
        <p>
          Somebody changed the password of this user outside Redgres. Choose <Ui>Rotate</Ui> on the database, then put
          the new password into your application.
        </p>
      </Case>
      <Case see="The connection URLs are missing on a database">
        <p>
          Redgres has no saved password for this database, because it was made elsewhere or its password was changed
          there. Choose <Ui>Rotate</Ui> to make a new one, then put the new URL into your application. If there is no{" "}
          <Ui>Rotate</Ui>, see{" "}
          <DocLink to="postgres-databases" at="A database that was made by hand">
            A database that was made by hand
          </DocLink>
          .
        </p>
      </Case>
      <Case see="“permission denied for table …”, or tables that cannot be opened">
        <p>
          They belong to another user, often because a dump was restored as <code>postgres</code>. See{" "}
          <DocLink to="postgres-databases" at="Tables of another user">
            Tables of another user
          </DocLink>
          .
        </p>
      </Case>
      <Case see="An application on another computer cannot connect to PostgreSQL">
        <p>
          Look at <Ui>Settings</Ui>, under <Ui>PostgreSQL</Ui>. If access is closed, open it. If it is open, the address
          of that computer has to stand in the list, and the firewall of your hosting company has to let ports 5432 and
          6432 through. See{" "}
          <DocLink to="postgres-connect" at="If it does not connect">
            If it does not connect
          </DocLink>
          .
        </p>
        <Cmd id="ports-redgres" />
        <Cmd id="postgres-access-rules" />
      </Case>
      <Case see="A database is not deleted because of its backup">
        <p>
          The last backup must be from the last 24 hours, have passed its restore test, and have left this server. Make
          one on the page <Ui>Backup and restore</Ui>, wait for its test, and download it or send it away with{" "}
          <Ui>Copy now</Ui>. See{" "}
          <DocLink to="postgres-databases" at="Delete a database">
            Delete a database
          </DocLink>
          .
        </p>
      </Case>
      <Case see="Rows or a whole database were deleted by mistake">
        <p>
          An earlier backup still has them. <DocLink to="restore" /> shows how to take back single rows, a database, or
          one that is gone. For one table there is <DocLink to="table-deleted" />. What was written since then stays.
        </p>
      </Case>
      <H2>PgBouncer</H2>
      <Case see="Port 5432 works and port 6432 does not">
        <p>
          PgBouncer is down, or the program does not encrypt. PgBouncer refuses connections without encryption, so set{" "}
          <code>sslmode=require</code>.
        </p>
        <Cmd id="pgbouncer-status" />
        <Cmd id="logs-pgbouncer" />
      </Case>
      <Case see="“prepared statement … does not exist”, or settings are forgotten between two queries">
        <p>
          If the name of the statement begins with <code>pdo_stmt_</code>, the program is written in PHP, such as
          Laravel, and it loses rows. It needs{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            one more setting
          </DocLink>
          .
        </p>
        <p>
          Behind the pooler, two transactions can run on different connections. Settings for a session get lost there,
          and so do prepared statements that a program writes as SQL with <code>PREPARE</code>. Use port 5432 for them.
          Which programs need a setting for their own prepared statements stands under{" "}
          <DocLink to="postgres-connect" at="If it does not connect">
            If it does not connect
          </DocLink>
          .
        </p>
      </Case>
      <Case see="Rows are missing or stand in the wrong table, and there was no error">
        <p>
          If the application uses port 6432 and is written in PHP, such as Laravel, or in Go with lib/pq, such as Gitea,
          it needs one more setting there. Set it at once, and then look at the data. See{" "}
          <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
            PHP, Laravel and Go with lib/pq
          </DocLink>
          .
        </p>
      </Case>
      <H2>Redis</H2>
      <Case see="Redis is Unavailable">
        <p>
          Redis runs in Docker. Look at Docker first, then at the container. If the container stopped, start it and read
          its log.
        </p>
        <Cmd id="docker-status" />
        <Cmd id="logs-redis" />
        <Cmd id="redis-start" />
      </Case>
      <Case see="“Another program of this server has the port of …”">
        <p>
          While Redis, PostgreSQL or PgBouncer does not run, every account of the server can use its port, and then the
          service cannot start. Redgres looks who answers there and sends that program nothing. See which one it is:
        </p>
        <Cmd id="ports-taken" />
        <p>
          End it. If it belongs to a service, stop that service, because it would come back. Then restart Redis or
          PostgreSQL on the page <Ui>Updates and clean-up</Ui>.
        </p>
        <p>
          If you do not know the program, somebody else may be using its account. Applications do not look who answers
          them, so they may have sent it their passwords: choose <Ui>Rotate</Ui> for the Redis users and databases that
          they use.
        </p>
      </Case>
      <Case see="Redis answers “OOM command not allowed” or “MISCONF”">
        <p>
          OOM means that its memory limit is reached and nothing may be removed. MISCONF means that it cannot write to
          the disk. Look at memory and disk.
        </p>
        <Cmd id="redis-memory" />
        <Cmd id="redis-persistence" />
      </Case>
      <Case see="“Redgres has no password for this user that works”">
        <p>
          The user was made with Redgres 1.3.0 or older, or its password was changed outside Redgres. Choose{" "}
          <Ui>Rotate</Ui> to make a new one, which is saved. The old one stops working, so put the new URL into your
          application at once.
        </p>
      </Case>
      <Case see="Redis users are gone after a restart">
        <p>
          This server keeps them only in memory. Make them again, and turn on the file:{" "}
          <DocLink to="redis-restart" at="If Redis has no ACL file">
            If Redis has no ACL file
          </DocLink>
          .
        </p>
      </Case>
      <H2>Backups and disk</H2>
      <Case see="“The last backup did not work.” or “There is no backup from the last …”">
        <p>
          The page <Ui>Backup and restore</Ui> says why, and the log names the step.{" "}
          <DocLink to="backups" at="If something is wrong">
            If something is wrong
          </DocLink>{" "}
          explains the codes.
        </p>
        <Cmd id="logs-backup" />
        <Cmd id="backup-run" />
      </Case>
      <Case see="The disk is full">
        <ol>
          <li>Find out what takes the space.</li>
          <li>Shorten the logs. That is always safe.</li>
          <li>
            Delete old backups on the page <Ui>Backup and restore</Ui>, or choose under <Ui>Automatic backups</Ui> there
            that fewer days are kept.
          </li>
          <li>Get a bigger disk if the databases themselves have grown.</li>
        </ol>
        <p>
          Never delete files below <DatabaseFiles /> by hand. That destroys the databases.{" "}
          <DocLink to="disk-space" at="If the disk is full">
            If the disk is full
          </DocLink>{" "}
          has every step.
        </p>
        <Cmd id="health-disk-large" />
        <Cmd id="logs-tidy" />
      </Case>
      <H2>Tools and terminal</H2>
      <Case see="“pgAdmin has no address yet”">
        <p>
          pgAdmin and Redis Insight open only on a domain. See <DocLink to="connect-domain" />.
        </p>
      </Case>
      <Case see="“Open this tool from the Redgres console.”">
        <p>
          You opened the address of the tool directly, or its sign-in is over. Open it from its page in the console:{" "}
          <Ui>pgAdmin</Ui> below PostgreSQL, or <Ui>Redis Insight</Ui> below Redis.
        </p>
      </Case>
      <Case see="The terminal says that it is off">
        <p>Turn it on once over SSH.</p>
        <Cmd id="terminal-on" />
      </Case>
      <H2>If nothing helps</H2>
      <p>
        Find the request in <Ui>Audit</Ui>, choose <Ui>Copy request ID</Ui>, and search for it in the log of the
        console. If you ask somebody for help, send the message and the lines of the log, never{" "}
        <code>/etc/redgres</code>, a password or a connection URL.
      </p>
    </>
  );
}

export function AllCommands() {
  const { onTry } = useContext(DocsContext);
  const [filter, setFilter] = useState("");
  const wanted = useDeferredValue(filter);
  const found = filterCommands(wanted, useServerSystem());
  const groups = commandGroups
    .map((group) => ({ ...group, commands: found.filter((command) => command.group === group.id) }))
    .filter((group) => group.commands.length > 0);

  return (
    <>
      <p className="doc-lead">
        Every server command of this documentation. They are typed as root: if you came in over SSH as another user,
        type <code>sudo -i</code> once
        <On system="debian">
          , or <code>su -</code> on a Debian without it
        </On>
        . In the terminal of this console you are root already.
      </p>
      <p>
        Words in capitals, such as <code>DATABASE</code>, stand for something of yours. A command that changes or
        interrupts something says so. All others only read.
      </p>
      <div className="doc-filter">
        <label htmlFor="command-filter">Filter commands</label>
        <input
          id="command-filter"
          type="search"
          autoComplete="off"
          spellCheck={false}
          autoCorrect="off"
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        />
        <p className="muted-copy" role="status">
          {wanted.trim() === ""
            ? `${found.length} commands`
            : found.length === 0
              ? "No command matches"
              : found.length === 1
                ? "1 command matches"
                : `${found.length} commands match`}
        </p>
      </div>
      {/* While a filter hides some groups, their names would lead nowhere. */}
      {wanted.trim() === "" ? <Headings /> : null}
      {groups.map((group) => (
        <section key={group.id} className="doc-command-group" aria-label={group.title}>
          <H2>{group.title}</H2>
          {group.commands.map((command) => (
            <CommandLine key={command.id} command={command} onTry={onTry} asHeading />
          ))}
        </section>
      ))}
      {groups.length === 0 ? (
        <p>Nothing here matches “{wanted.trim()}”. Try one word, such as restart or disk.</p>
      ) : null}
    </>
  );
}

export function Words() {
  return (
    <>
      <Lead>Short explanations of the words this console and these articles use, in alphabetical order.</Lead>
      <Terms>
        <Term name="ACL user">
          A login of Redis with its own password, keys and commands. ACL stands for access control list.
        </Term>
        <Term name="API key">
          A secret that lets a script or an AI assistant use this console, with the rights you chose and an end. It is
          not the Cloudflare token, and not a Redis key.
        </Term>
        <Term name="Audit">The list of what was done in this console, when and from where.</Term>
        <Term name="Backup">
          What was saved in one go: all databases with their users, Redis, and the records of the console.
        </Term>
        <Term name="Capability">
          One right of an API key, such as <code>postgres.read</code>.
        </Term>
        <Term name="Certificate">Proves that a server is who it says, and makes encryption possible.</Term>
        <Term name="Cloudflare Access">The sign-in by Cloudflare that stands in front of the console.</Term>
        <Term name="Cloudflare Tunnel">The connection from this server to Cloudflare that carries the console.</Term>
        <Term name="Cluster">
          All databases of one PostgreSQL server together. This server has one cluster, called main.
        </Term>
        <Term name="Container">A program that runs apart from the rest of the system, here with Docker.</Term>
        <Term name="Copy outside this server">
          A backup that you downloaded, or that Redgres or a command of yours sent away.
        </Term>
        <Term name="Direct">A connection to PostgreSQL itself, on port 5432.</Term>
        <Term name="Empty">Delete every row and keep the table. SQL calls this TRUNCATE.</Term>
        <Term name="Eviction">Redis removes a key because its memory is full.</Term>
        <Term name="Expiry">The time after which Redis removes a key by itself.</Term>
        <Term name="Helper">
          A small service that runs as root and does one thing for the console: open the shell, or read the logs.
        </Term>
        <Term name="Journal">The log of Linux. Most services write to it, and journalctl reads it.</Term>
        <Term name="Log">What a program writes down while it works, line by line, with the time.</Term>
        <Term name="Loopback">The address 127.0.0.1. It means this machine, and nobody else can reach it.</Term>
        <Term name="MCP">
          Model Context Protocol, the way AI assistants use the tools of other programs. Redgres offers its API as such
          tools.
        </Term>
        <Term name="Owner">You: the one person who signs in to this console.</Term>
        <Term name="pgAdmin">A complete tool for PostgreSQL, for your own SQL and the structure of tables.</Term>
        <Term name="PgBouncer">A program that shares a few PostgreSQL connections among many clients.</Term>
        <Term name="Pooled">A connection through PgBouncer, on port 6432.</Term>
        <Term name="Prefix">The beginning of a Redis key. It says which keys an ACL user can reach.</Term>
        <Term name="Preset">A ready-made set of Redis commands for one purpose.</Term>
        <Term name="Project database">A database for one of your applications, with a user of its own.</Term>
        <Term name="Prompt">
          The line ending in <code>#</code> where the shell waits for a command.
        </Term>
        <Term name="Protected">Belongs to PostgreSQL, Redis or Redgres and cannot be changed here.</Term>
        <Term name="Recovery code">Signs you in once, in place of the code from your phone.</Term>
        <Term name="Redis Insight">
          A complete tool for Redis, for commands of your own and special types of values.
        </Term>
        <Term name="Restore test">
          Redgres restores one backup of each day, and each that you make by hand, into a closed copy, to prove that it
          works.
        </Term>
        <Term name="Role">The word of PostgreSQL for a user.</Term>
        <Term name="Root">The administrator of Linux, who may do everything on this server.</Term>
        <Term name="Rotate">Replace a password with a new one.</Term>
        <Term name="Second step">
          A code from an app on your phone, which the sign-in asks for after your password.
        </Term>
        <Term name="Service">A program that runs all the time. systemctl starts and stops it.</Term>
        <Term name="Service token">
          A pair of values from Cloudflare that lets a program through Cloudflare Access.
        </Term>
        <Term name="Shell">The program that takes your commands, runs them and prints the answers.</Term>
        <Term name="SSH">The encrypted way to work on a server from another computer.</Term>
        <Term name="Ticket">The window that shows a password after you created, revealed or rotated it.</Term>
        <Term name="TLS">The encryption of connections. PostgreSQL calls it SSL.</Term>
        <Term name="Transaction">Several changes that happen together or not at all.</Term>
        <Term name="Vault">The encrypted store of the passwords of databases and Redis users.</Term>
      </Terms>
      <p>
        Missing a word? <DocLink to="what-redgres-does" /> explains the parts of the server.
      </p>
    </>
  );
}
