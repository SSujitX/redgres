import { logNames } from "../../logs/sources";
import { Cmd, DatabaseFiles, DocLink, Example, H2, Lead, On, Term, Terms, Ui } from "../articleParts";

const restoreGuide = "https://github.com/SSujitX/redgres/blob/master/docs/BACKUP_RECOVERY.md";

export function Terminal() {
  return (
    <>
      <Lead>
        The page <Ui>Terminal</Ui> is a command line on this server, in the browser. Every command there runs as root,
        the administrator who may do everything. It is off until you turn it on.
      </Lead>
      <H2>Turn it on</H2>
      <p>
        This works only on the server, so that nobody who breaks into the console can do it. Connect with SSH once, run
        this and type your Redgres password. If you did not sign in as root, type <code>sudo -i</code> first
        <On system="debian">
          , or <code>su -</code> on a Debian without it
        </On>
        .
      </p>
      <Cmd id="terminal-on" />
      <p>
        Then open <Ui>Terminal</Ui> and choose <Ui>Check again</Ui>. The full installer asks whether you want the
        terminal, so it may be on already.
      </p>
      <H2>Open it</H2>
      <ol>
        <li>
          Open <Ui>Terminal</Ui>, enter your Redgres password and choose <Ui>Connect</Ui>.
        </li>
        <li>
          Type a command and press <kbd>Enter</kbd>. The line ending with <code>#</code> means that the server waits for
          you.
        </li>
        <li>
          <kbd>Ctrl</kbd> <kbd>C</kbd> stops a command that runs. <Ui>End</Ui> closes the shell.
        </li>
      </ol>
      <p>
        It is the password you sign in to Redgres with, not the password of the server. Five wrong attempts lock the
        terminal, for one minute at first and up to 15.
      </p>
      <p>
        When you change your Redgres password, the terminal gets the new one at the same moment. If it could not take it
        over, for example because it was locked, the sign-in page says so. Then run the command above again.
      </p>
      <H2>Use the commands of this documentation</H2>
      <p>
        <Ui>Commands</Ui> opens the list beside the terminal, and <Ui>Put into terminal</Ui> stands next to a command in
        these articles. Both put the command at the prompt and do not run it. Read it, replace the words in capitals, then
        press <kbd>Enter</kbd>.
      </p>
      <H2>What happens when you leave</H2>
      <Terms>
        <Term name="Another page of the console">The terminal stays open. Go back to it without the password.</Term>
        <Term name="The connection breaks">
          Redgres connects again by itself for two minutes. After that it asks for the password. The shell goes on.
        </Term>
        <Term name="You reload the page or open another tab">It asks for the password, and <Ui>Reconnect</Ui> goes on with the same shell.</Term>
        <Term name="You type nothing for 30 minutes">The screen is covered. The password opens it, and the shell goes on.</Term>
        <Term name="You sign out">The terminal is disconnected. A command that is running goes on.</Term>
        <Term name="Nobody looks at it for an hour">A shell that does nothing ends.</Term>
        <Term name="24 hours">Every shell ends.</Term>
      </Terms>
      <p>
        There is one shell at a time. Opening it on another computer takes it over from the first. For work that lasts
        longer than a day, start it with <code>nohup</code> or in <code>tmux</code>.
      </p>
      <H2>If it does not open</H2>
      <Terms>
        <Term name="It says that the console is not encrypted">
          The terminal works only on your domain, or through an SSH port forward. The setup address on port 8989 never
          gets one. See <DocLink to="connect-domain" />.
        </Term>
        <Term name="It says that it is off">Run the command that turns it on, above.</Term>
        <Term name="It says that it still has an older password">
          It did not take over your last change. Run the command that turns it on again, with your present password.
        </Term>
        <Term name="You forgot your password">
          Set a new one on the server. The terminal gets it too. See <DocLink to="your-account" />.
        </Term>
        <Term name="Nothing answers">Look at the helper that runs the shell, and at its log.</Term>
      </Terms>
      <Cmd id="terminal-status" />
      <Cmd id="terminal-units" />
      <Cmd id="logs-terminal" />
      <H2>Is it safe?</H2>
      <p>
        While the terminal is on, whoever can pass Cloudflare Access and knows your Redgres password has full control of
        this server. That is the same as an SSH login, but it is one more way in. If you do not need it, leave it off or
        turn it off again.
      </p>
      <p>
        If you created your account on the setup address, your password was not encrypted on its way. Change it once your
        domain works.
      </p>
      <p>
        <Ui>Audit</Ui> records when the terminal was opened, taken over and ended. What you type and what the server
        answers is not recorded by Redgres. The shell keeps its usual history of commands in root&apos;s home directory,
        so do not type passwords into a command.
      </p>
      <Cmd id="terminal-off" />
      <H2>What it cannot do</H2>
      <p>
        You can update Redgres from the terminal. You cannot remove Redgres from it, because that would remove the
        terminal while it works. Use SSH for that.
      </p>
    </>
  );
}

/** A log under the name it has on the page Logs. */
function LogName({ id }: { id: string }) {
  return <Ui>{logNames.get(id)}</Ui>;
}

export function Logs() {
  return (
    <>
      <Lead>
        A log is the diary of a program. The page <Ui>Logs</Ui> shows the log of every part of this server. When
        something fails, the reason almost always stands there.
      </Lead>
      <H2>Read a log</H2>
      <ol>
        <li>
          Choose the log, for example <LogName id="postgres" />.
        </li>
        <li>
          Choose a time, and <Ui>Errors</Ui> or <Ui>Warnings</Ui>.
        </li>
        <li>Read from the bottom up. The newest line is last, and the first error of a series is usually the cause.</li>
      </ol>
      <p>
        The page adds new lines by itself. Scroll up and it holds still; <Ui>Newest</Ui> goes back down.{" "}
        <Ui>Look further back</Ui> appears when a search has not seen the whole log yet. <Ui>Copy</Ui> and <Ui>Save</Ui>{" "}
        take the lines you see.
      </p>
      <H2>What each log tells you</H2>
      <Terms>
        <Term name={<LogName id="redgres" />}>
          The console: its start, requests that failed, changes of the domain. The request ID from an error message or
          from <Ui>Audit</Ui> leads to the right line.
        </Term>
        <Term name={<LogName id="backup" />}>
          The steps of each night. The last line says that the backup succeeded, or names the step that failed.
        </Term>
        <Term name={<LogName id="terminal" />}>When the terminal was opened, refused and ended.</Term>
        <Term name={<LogName id="tunnel" />}>
          The connection to Cloudflare. “Registered tunnel connection” is good. Single lines about a lost connection that
          is made again are normal.
        </Term>
        <Term name={<LogName id="certificates" />}>
          Quiet for weeks. A line that a certificate is not due for renewal is good. Errors matter only if they repeat.
        </Term>
        <Term name={<LogName id="postgres" />}>
          “checkpoint starting” and “checkpoint complete” are normal. ERROR is a statement of an application that failed,
          such as a duplicate value; the application has to deal with it. FATAL is a connection that was refused, often a
          wrong password. PANIC is a serious fault of the server.
        </Term>
        <Term name={<LogName id="pgbouncer" />}>
          A line of statistics every minute is normal. “closing because: client close request” is normal too. Look for
          “login failed” and “no more connections allowed”.
        </Term>
        <Term name={<LogName id="redis" />}>
          Lines about a background save or a rewrite of the append only file are normal. Look for “Can&apos;t save”, “No
          space left” and “OOM”.
        </Term>
        <Term name={<LogName id="pgadmin" />}>One line for each request. Read it when pgAdmin does not open.</Term>
        <Term name={<LogName id="redisinsight" />}>One line for each request. Read it when Redis Insight does not open.</Term>
        <Term name={<LogName id="system" />}>
          All services of this server in one log. Use it when you do not know where to look, with a short time.
        </Term>
        <Term name={<LogName id="kernel" />}>
          Disks, memory, network. “Out of memory: Killed process” means that Linux ended a program. “I/O error” means that
          a disk may be failing.
        </Term>
        <Term name={<LogName id="sign-ins" />}>
          SSH. Failed attempts from strange addresses come all day on every server. An “Accepted” line you cannot explain
          is an alarm.
        </Term>
        <Term name={<LogName id="firewall" />}>
          What the firewall blocked. Many lines are normal. Empty when the firewall is off.
          <On system="rhel">
            {" "}
            firewalld writes these lines only after you tell it to, see{" "}
            <DocLink to="firewall-ports" at="Turn the firewall on" />.
          </On>
        </Term>
        <Term name={<LogName id="packages" />}>What was installed and updated, and when. Compare it with the time a problem began.</Term>
        <Term name={<LogName id="docker" />}>The program that runs the containers.</Term>
      </Terms>
      <p>
        A log listed under <Ui>Not on this server</Ui> belongs to something you did not install.
      </p>
      <H2>What logs can reveal</H2>
      <p>
        Redgres blanks passwords and tokens it recognises and writes <code>[hidden]</code>. It cannot recognise
        everything. PostgreSQL writes the text of a statement that failed, with the data in it. Read a log before you
        give it to somebody.
      </p>
      <H2>The same with commands</H2>
      <p>These commands read the same logs. They help when the console itself does not open.</p>
      <Cmd id="logs-redgres" />
      <Cmd id="logs-postgres" />
      <Cmd id="logs-redis" />
      <Cmd id="logs-errors" />
      <p>
        <DocLink to="commands" at="Logs">
          All commands
        </DocLink>{" "}
        has one for each log.
      </p>
      <H2>If you need more detail</H2>
      <p>The console can write more for a while. Turn it off afterwards, because it makes the log long.</p>
      <Cmd id="logs-debug-on" />
      <Cmd id="logs-debug-off" />
    </>
  );
}

export function LiveStats() {
  return (
    <>
      <Lead>
        <Ui>Live stats</Ui> shows how busy this server is, what uses it, and what is about to run out. The numbers are new
        every two seconds.
      </Lead>
      <H2>The last hour</H2>
      <p>
        Four charts stand under each other and share one time. Point at any of them: the line runs through all four, and
        the numbers on the right are then those of that moment. So you see whether the processor was busy because the disk
        was, or because somebody loaded a lot of data.
      </p>
      <Terms>
        <Term name="Processor">How much of all cores together is in use.</Term>
        <Term name="Memory">What programs need. What Linux only borrows for files does not count, because it gives it back.</Term>
        <Term name="Network">
          What this server received stands above the line, what it sent below. <Ui>This server</Ui> has the total since it
          started.
        </Term>
        <Term name="Disk activity">What was read stands above the line, what was written below.</Term>
      </Terms>
      <p>
        With the keyboard, go to the row of times with <kbd>Tab</kbd>. The arrow keys move the moment,{" "}
        <kbd>Page Up</kbd> and <kbd>Page Down</kbd> move it by five minutes, and <kbd>Esc</kbd> goes back to now. All times
        are in UTC, like those of the logs and the audit log. So you can look up in <DocLink to="logs" /> what happened at a
        peak.
      </p>
      <p>
        A peak is no fault. A processor that is busy for a long time, or a memory that fills up more every day, is one. The
        page says so at the top when it happens.
      </p>
      <H2>What uses the server</H2>
      <p>
        Every service of Redgres has a row of its own, with its share of the whole processor and its memory.{" "}
        <Ui>Everything else</Ui> is the system and every program that does not belong to Redgres. If that is the largest
        row, look at <Ui>Busiest processes</Ui> below. It names each program and the account it runs as.
      </p>
      <p>
        If PostgreSQL is busy, one slow query is often the reason. This shows what it is doing:
      </p>
      <Cmd id="postgres-running" />
      <H2>Memory</H2>
      <p>
        Up to about 90% is normal for a server that is well used. When nothing is left, Linux ends a program, and often
        that is PostgreSQL. More memory from your hosting company helps for good. Swap helps with short peaks only.
      </p>
      <p>
        Linux also uses memory that is left over: it keeps copies of files there, because reading them again is faster. The
        chart does not count these copies, because every program gets their place as soon as it needs it.{" "}
        <Ui>Free up space</Ui> gives it back at once, and the chart stays the same.
      </p>
      <p>
        A new installation gives PostgreSQL a quarter of the memory for its copies of data, and Redis at most another
        quarter. Below about 2 GB it is an eighth each. What PostgreSQL gets is in <code>redgres-memory.conf</code>, in the
        folder <code>conf.d</code> of its settings, and counts after a restart of PostgreSQL. For Redis see{" "}
        <DocLink to="redis-keys" />.
      </p>
      <p>
        PostgreSQL shares a part of its memory between its processes. The row counts that part once, the list of processes
        counts it for each of them, so the two do not add up.
      </p>
      <H2>Free up memory and disk</H2>
      <ol>
        <li>
          Choose <Ui>Free up space</Ui> at the top of the page. The window shows the memory that holds copies of files, and
          what nothing needs on the disk, each with its size. If there is nothing to choose, it says why. Memory can be
          freed once in ten minutes, and the window says when that is possible again.
        </li>
        <li>Remove the check from what should stay, and enter your Redgres password.</li>
        <li>
          Choose <Ui>Free up</Ui>. The page shows how it goes on, and then how much was freed.
        </li>
      </ol>
      <p>
        No program is stopped, and databases, backups, logs and settings are not touched. After you freed memory, databases
        read from the disk and are slower for a while, until Linux has its copies again. So do this when you need it, not
        every day. <Ui>Make room</Ui> in the warning about a full disk leaves the memory out, because it makes no room there.
        If programs themselves fill the memory, it does not help: the list above shows which one it is.{" "}
        <DocLink to="updates" /> explains each part on the disk.
      </p>
      <H2>Load and waiting</H2>
      <p>
        <Ui>Load</Ui> is three numbers: how much work wanted to run in the last 1, 5 and 15 minutes. As long as they stay
        below the number of cores, nothing has to wait.
      </p>
      <Terms>
        <Term name="Waits for the disk">
          Above about 20% for a long time, the disk is too slow for the work. Often a missing index makes PostgreSQL read
          far too much.
        </Term>
        <Term name="Waits for its host">
          Your server shares a machine with others, and they take processor time from it. You cannot change that here. Above
          about 10% for days, ask your hosting company.
        </Term>
      </Terms>
      <H2>If a number is missing</H2>
      <p>
        <Ui>Not measured</Ui> means that the system does not tell Redgres. This happens in containers and on some small
        virtual servers, and it is no fault. The last hour is kept in memory only, so after a restart of the console the
        charts begin anew.
      </p>
      <p>
        Redgres reads the names of programs, never what was typed behind them, because some programs get passwords that way.
      </p>
      <H2>The same with commands</H2>
      <Cmd id="health-watch" />
      <Cmd id="health-memory" />
      <Cmd id="health-load" />
      <Cmd id="health-processors" />
      <Cmd id="health-waiting" />
      <Cmd id="health-network" />
      <Cmd id="health-disk" />
      <Cmd id="health-containers" />
    </>
  );
}

export function Services() {
  return (
    <>
      <Lead>
        A service is a program that runs all the time. This article shows how to see whether each one runs, how to
        restart it, and what stops while you do.
      </Lead>
      <H2>See everything at once</H2>
      <p>
        <Ui>Health and backups</Ui> shows the services with a word for each. <Ui>Reachable</Ui> is good. <Ui>Unavailable</Ui> means
        that Redgres got no answer. <Ui>Not set up</Ui> means that it was never installed, which is no fault. On the
        server, these two commands show the same.
      </p>
      <p>
        To restart one, go to <Ui>Updates and clean-up</Ui>, <Ui>Restart</Ui>. The commands below do the same, and help when
        the console is not there.
      </p>
      <Cmd id="services-list" />
      <Cmd id="services-containers" />
      <H2>What stops with what</H2>
      <div className="doc-table-wrap">
        <table className="doc-table">
          <thead>
            <tr>
              <th scope="col">You restart</th>
              <th scope="col">What is away</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">Redgres</th>
              <td>This console. Applications notice nothing</td>
            </tr>
            <tr>
              <th scope="row">PostgreSQL</th>
              <td>All databases, also through PgBouncer, for some seconds</td>
            </tr>
            <tr>
              <th scope="row">PgBouncer</th>
              <td>Connections on port 6432. Port 5432 goes on</td>
            </tr>
            <tr>
              <th scope="row">Redis</th>
              <td>Redis for some seconds. The data stays</td>
            </tr>
            <tr>
              <th scope="row">Docker</th>
              <td>Redis, pgAdmin and Redis Insight</td>
            </tr>
            <tr>
              <th scope="row">Tunnel</th>
              <td>The console and the tools on your domain. Databases go on</td>
            </tr>
          </tbody>
        </table>
      </div>
      <H2>Redgres</H2>
      <Cmd id="redgres-status" />
      <Cmd id="redgres-health" />
      <Cmd id="redgres-restart" />
      <p>If you typed the restart into the terminal of the console, it connects again by itself.</p>
      <H2>PostgreSQL</H2>
      <Cmd id="postgres-clusters" />
      <Cmd id="postgres-restart" />
      <p>
        If it was stopped, restarting by this name may find nothing. Then start it with its version:
      </p>
      <Cmd id="postgres-start" />
      <H2>PgBouncer</H2>
      <Cmd id="pgbouncer-status" />
      <Cmd id="pgbouncer-restart" />
      <H2>Redis</H2>
      <Cmd id="redis-ping" />
      <Cmd id="redis-restart" />
      <Cmd id="redis-start" />
      <H2>Docker</H2>
      <Cmd id="docker-status" />
      <Cmd id="docker-restart" />
      <H2>Tunnel</H2>
      <Cmd id="tunnel-status" />
      <Cmd id="tunnel-restart" />
      <H2>If a service does not start</H2>
      <ol>
        <li>Read its log. The last error before the end is the reason.</li>
        <li>Look at the disk. A full disk stops PostgreSQL and Redis.</li>
        <li>Think of what changed last: a setting, an update, a new certificate. Take that back.</li>
        <li>
          Restarting again and again without reading does not help, and systemd stops trying after a few failures.
        </li>
      </ol>
      <Cmd id="services-failed" />
      <Cmd id="health-disk" />
    </>
  );
}

export function Backups() {
  return (
    <>
      <Lead>
        Redgres backs up all databases, Redis and its own state every night, and tests each backup by restoring it into a
        throwaway copy. You have to do one thing yourself: send a copy to another server.
      </Lead>
      <H2>What happens every night</H2>
      <ol>
        <li>Between 02:30 and 03:00, in the time zone of the server, a backup begins. Your applications go on.</li>
        <li>Everything is written into a new set with a checksum for each file.</li>
        <li>The set is restored into a throwaway copy and compared. This is the restore test.</li>
        <li>If you set up a copy command, the set is sent away.</li>
        <li>Old sets are deleted. The newest 7 stay.</li>
      </ol>
      <p>
        If the server was off at that time, the backup runs after the next start. This belongs to the full installation;
        an installation of the application alone has no backups.
      </p>
      <H2>See whether it worked</H2>
      <p>
        <Ui>Health and backups</Ui> shows <Ui>Last backup</Ui>, <Ui>Last restore test</Ui> and <Ui>Copy on another server</Ui>. A
        warning appears when a run failed, when there is no backup from the last 36 hours, and when no restore test has
        passed for 30 days.
      </p>
      <Cmd id="backup-status" />
      <Cmd id="backup-next" />
      <H2>Make a backup now</H2>
      <p>Do this before an update, before you change a database by hand, and before you delete one.</p>
      <Cmd id="backup-run" />
      <Cmd id="backup-stop" />
      <H2>What is in a set, and what is not</H2>
      <Terms>
        <Term name="In it">
          All databases, the users with their password fingerprints, the vault, Redis with its users, and the owner
          account and audit list of the console.
        </Term>
        <Term name="Not in it">
          Everything below <code>/etc/redgres</code>, and so the vault key. Also certificates, the Cloudflare token, the
          settings files of PostgreSQL, and files your applications keep on the disk.
        </Term>
      </Terms>
      <p>
        Keep the vault key separately:{" "}
        <DocLink to="files-settings" at="Keep the keys somewhere safe">
          Keep the keys somewhere safe
        </DocLink>
        .
      </p>
      <H2>Copy the backups off this server</H2>
      <p>
        The sets lie on the same disk as the databases. If the server is lost, they are lost with it. Redgres runs a
        command of yours after each backup and gives it the directory of the set. The example uses restic, which encrypts
        everything before it leaves.
      </p>
      <Cmd id="backup-offhost-restic" />
      <Cmd id="backup-offhost-prepare" />
      <p>
        Put one line into each file. The first says where the copy goes, the second is a long password you make up. Keep
        that password away from this server too: without it nobody can read the copy.
      </p>
      <p>
        <code>editor</code> opens nano, unless you chose another editor. In nano, <kbd>Ctrl</kbd> <kbd>O</kbd> and{" "}
        <kbd>Enter</kbd> save, and <kbd>Ctrl</kbd> <kbd>X</kbd> leaves.
      </p>
      <Example title="Edit both files">
        {"editor /etc/redgres-offhost/repository\neditor /etc/redgres-offhost/password"}
      </Example>
      <Terms>
        <Term name="A restic REST server">
          <code>rest:https://backup.example.com/redgres</code>
        </Term>
        <Term name="Another server with SSH">
          <code>sftp:backup@backup.example.com:/srv/redgres</code>. The backup cannot see the SSH keys of root, so the
          copy command has to name the key and the known hosts file with the option <code>sftp.args</code> of restic.
        </Term>
      </Terms>
      <Cmd id="backup-offhost-init" />
      <Cmd id="backup-offhost-script" />
      <Cmd id="backup-offhost-set" />
      <p>
        Now make a backup. <Ui>Copy on another server</Ui> must then show a time. The command must send the set over the
        network: it runs without access to other disks. Redgres never deletes old copies on the other server.
      </p>
      <H2>If a backup fails</H2>
      <p>The log and the status name a code. The older sets stay whole.</p>
      <Cmd id="logs-backup" />
      <Terms>
        <Term name={<code>disk_full</code>}>
          Not enough room for the set or for the test, which needs about twice the size of all databases. Free space, or
          keep fewer sets with <code>REDGRES_BACKUP_KEEP</code>.
        </Term>
        <Term name={<><code>postgres_unavailable</code>, <code>redis_unavailable</code></>}>
          The service did not answer. Start it, then run the backup again.
        </Term>
        <Term name={<><code>postgres_backup_failed</code>, <code>redis_backup_failed</code>, <code>sqlite_backup_failed</code></>}>
          A tool failed. The log names the step and the database.
        </Term>
        <Term name={<code>restore_test_failed</code>}>
          The set was written but could not be restored. Do not rely on it. The log names the database. If it says that
          memory is short, Redis needs as much free memory as it uses.
        </Term>
        <Term name={<code>off_host_failed</code>}>
          The set is good, the copy is not. Check the copy command and the other server.
        </Term>
        <Term name={<code>storage_failed</code>}>
          The directory of the backups has the wrong owner or rights. It must belong to <code>redgres</code>.
        </Term>
        <Term name={<code>retention_failed</code>}>The set is good, but old sets could not be deleted. Watch the disk.</Term>
        <Term name={<code>not_supported</code>}>
          PostgreSQL or Redis is not on this server, or the port in the settings is not the one of the installed cluster.
        </Term>
        <Term name={<><code>cancelled</code>, <code>timed_out</code>, <code>interrupted</code></>}>
          The run was stopped or the server went down. Run it again.
        </Term>
      </Terms>
      <H2>What backups cannot do</H2>
      <ul>
        <li>They bring back the state of the last backup, not of any minute. Up to a day of work can be missing.</li>
        <li>The sets are not encrypted. Whoever has one has all your data.</li>
        <li>The restore test proves that the files are good, not that your application works with them.</li>
        <li>
          A complete removal of Redgres deletes the sets on this server as well.
        </li>
      </ul>
      <p>
        <DocLink to="restore" /> shows the way back.
      </p>
    </>
  );
}

export function Restore() {
  return (
    <>
      <Lead>
        How to bring back one database, Redis, or the state of the console from a backup set. Do it over SSH or in the
        terminal, in one shell from the first to the last command.
      </Lead>
      <H2>Before you begin</H2>
      <ul>
        <li>You lose what was written after the backup. Check first that this is really what you want.</li>
        <li>Stop the application that uses the data.</li>
        <li>The damaged data is put aside first, not deleted. You need room for both.</li>
        <li>
          If you think that somebody broke into an application, do not restore its database this way. A dump can hold
          functions that run with full rights.
        </li>
      </ul>
      <H2>Choose the set</H2>
      <p>These commands take the newest set, check it and list what it holds.</p>
      <Cmd id="restore-choose" />
      <Cmd id="restore-check" />
      <Cmd id="restore-contents" />
      <p>
        For an older set, list the sets, then type <code>SET=/var/lib/redgres/backups/sets/NAME</code>. For a copy from
        another server, fetch its directory first and set SET to that.
      </p>
      <Cmd id="backup-sets" />
      <H2>Restore one database</H2>
      <p>
        Name the database and its file, put the damaged one aside, and restore. Go on only when a command ended without an
        error.
      </p>
      <Cmd id="restore-name" />
      <Cmd id="restore-move-aside" />
      <Cmd id="restore-database" />
      <p>If it says that a role does not exist, the user was deleted as well. Bring it back, then restore again:</p>
      <Cmd id="restore-role" />
      <p>
        Start your application and look at the data. Only when everything is right, delete the old copy. If the project had
        been deleted in Redgres, its saved password is gone too: choose <Ui>Rotate</Ui> on the database.
      </p>
      <Cmd id="restore-delete-old" />
      <H2>Restore Redis</H2>
      <p>
        This replaces all keys and all users except <code>default</code>. Redis is away until the last command. Run{" "}
        <Ui>Choose the newest set</Ui> first, in the same shell.
      </p>
      <Cmd id="restore-redis-prepare" />
      <Cmd id="restore-redis-load" />
      <Cmd id="restore-redis-start" />
      <p>
        Check it: Redis must answer NOAUTH, and <Ui>ACL users</Ui> must list your users. The old data stays in{" "}
        <code>/var/lib/redgres/redis/data.before-restore</code> until you delete it.
      </p>
      <p>
        The users have the passwords from the time of the backup. For one that you rotated or deleted since, Redgres has no
        password that works: choose <Ui>Rotate</Ui> on the user, and put the new URL into its application.
      </p>
      <Cmd id="redis-ping" />
      <H2>Restore the state of the console</H2>
      <p>
        This brings back the owner account, the domain settings and the audit list. It is needed only if the file is
        damaged. It does not touch PostgreSQL or Redis. Run <Ui>Choose the newest set</Ui> first.
      </p>
      <Cmd id="restore-console" />
      <p>
        API keys that you deleted after this backup work again, unless you changed your Redgres password since. Open{" "}
        <Ui>API and MCP</Ui> and delete them once more.
      </p>
      <H2>Restore everything on a new server</H2>
      <p>
        If the whole server is lost, you need three things from elsewhere: a copy of a set, the vault key, and the guide.
        This documentation is lost with the server, so save the guide now:{" "}
        <a href={restoreGuide} target="_blank" rel="noreferrer">
          Backup and recovery on GitHub
        </a>
        , section 8.3.
      </p>
      <H2>Afterwards</H2>
      <ol>
        <li>Check that your applications can sign in.</li>
        <li>
          <Ui>Reveal</Ui> the password of one database. This proves that the vault key fits.
        </li>
        <li>Make a new backup.</li>
      </ol>
      <Cmd id="backup-run" />
      <p>Try all this once on a test server, before you need it.</p>
    </>
  );
}

export function Updates() {
  return (
    <>
      <Lead>
        The page <Ui>Updates and clean-up</Ui> shows what is waiting on this server, installs it, makes room and restarts
        things. Nothing happens before you say so, and each action asks for your Redgres password.
      </Lead>
      <H2>What is waiting</H2>
      <p>
        Redgres looks once a day. <Ui>Look again</Ui> asks at once. The list shows each package with the version it has and
        the one it would get. Exactly these versions are installed. If something changed since you looked, nothing is
        installed and you see the new list.
      </p>
      <H2>Update Redgres</H2>
      <ol>
        <li>
          Read <Ui>Before you upgrade</Ui>. It has what you must know or do, from every version between yours and the new
          one. <Ui>What is new</Ui> stands below it. If the notes cannot be shown, the page links to them.
        </li>
        <li>
          Make a backup. <DocLink to="backups" /> shows how.
        </li>
        <li>
          Choose <Ui>Upgrade to</Ui> with the new version. The console is away for about a minute, and the page comes back by
          itself.
        </li>
      </ol>
      <p>
        Databases, users, passwords and settings stay. PostgreSQL, PgBouncer and Redis go on, and applications stay
        connected. If the new version does not start, the one from before comes back by itself.
      </p>
      <p>
        A dot in the menu at <Ui>Updates and clean-up</Ui> says that a version is out. Every release is also in the{" "}
        <a href="https://redgres.com/changelog/" target="_blank" rel="noreferrer">
          changelog
        </a>
        .
      </p>
      <H2>Update the system</H2>
      <p>
        Security updates matter most. Install them soon after they appear. They are marked in the list, and{" "}
        <Ui>Security only</Ui> leaves out the rest. PostgreSQL, PgBouncer, Docker and cloudflared do not say which of their
        updates are for security, so those are never marked. Install them soon as well.
      </p>
      <p>
        Updates of PostgreSQL, PgBouncer and Docker restart what they update. They stand apart and are not chosen, so that a
        database never goes down by surprise. Choose them in a quiet hour, after a backup. PostgreSQL stays within its
        version: it never goes from 17 to 18.
      </p>
      <p>
        <Ui>Held back</Ui> means that the system does not install a package now, for example because somebody fixed its
        version. Redgres leaves it alone. Redis, pgAdmin and Redis Insight are not in the list, because they change with
        Redgres. Do not change their images yourself: Redgres is tested with the ones it installed.
      </p>
      <H2>Clean up</H2>
      <Terms>
        <Term name="Downloaded packages">Installation files that are not needed any more. Often the largest part.</Term>
        <Term name="Unused packages">Old kernels and what came along with a program that is gone. The kernel that runs stays.</Term>
        <Term name="Old images">Earlier versions of Redis, pgAdmin and Redis Insight. An image of these three that you loaded yourself counts too, if no container uses it. All others stay.</Term>
        <Term name="Crash reports">What the system wrote down about programs that crashed.</Term>
      </Terms>
      <p>
        Databases, backups, logs and settings are never touched. <DocLink to="disk-space" /> shows how to limit logs and
        backups.
      </p>
      <H2>Restart a service or the server</H2>
      <p>
        A service that still runs the version from before an update says so. So does the server when a new kernel waits.
        Restarting the server takes everything away for a minute or two. The page waits and shows the result. It refuses a
        second restart within ten minutes, so that you can always get in.
      </p>
      <H2>If something does not work</H2>
      <Terms>
        <Term name="Something had changed">Look at the new list and start again. Nothing was installed.</Term>
        <Term name="Another program installs packages">
          <On system="debian">Often the system itself, which installs security updates in the morning. </On>
          <On system="rhel">Somebody runs dnf in a terminal, or the system does it by itself. </On>
          Try again some minutes later.
        </Term>
        <Term name="The package manager reported an error">
          Choose <Ui>Show the output</Ui>. The last lines name the package. If an earlier installation was cut off, this
          finishes it:
        </Term>
      </Terms>
      <Cmd id="health-packages-repair" />
      <Terms>
        <Term name="The helper is missing or does not begin">
          A small program on the server does the work. Look whether it is there, and start it. If it is missing, install the
          same version of Redgres again.
        </Term>
      </Terms>
      <Cmd id="care-status" />
      <Cmd id="care-start" />
      <Cmd id="update-repair" />
      <Cmd id="care-last" />
      <Cmd id="care-output" />
      <H2>The same with commands</H2>
      <p>
        These work in the terminal and over SSH, also when the console is away. They do not hold back what restarts a
        database.
      </p>
      <Cmd id="redgres-version" />
      <Cmd id="backup-run" />
      <Cmd id="update-redgres" />
      <Cmd id="health-updates-look" />
      <Cmd id="health-updates-list" />
      <Cmd id="health-updates-security" />
      <Cmd id="health-updates-install" />
      <Cmd id="health-packages-clean" />
      <Cmd id="health-packages-unused" />
      <Cmd id="health-images-list" />
      <Cmd id="health-image-delete" />
      <Cmd id="health-crashes" />
      <Cmd id="health-crashes-delete" />
      <Cmd id="health-restart-needed" />
      <Cmd id="health-reboot" />
      <p>
        <DocLink to="services" /> has the commands that restart one service.
      </p>
      <H2>Go back to an earlier version</H2>
      <p>
        Do this when a new version does not work for you. Only the program changes. Databases, Redis, passwords and
        backups stay as they are.
      </p>
      <Cmd id="releases-list" />
      <Cmd id="rollback" />
      <p>
        If the console does not start afterwards, the old version cannot read the newer state. Update again to come back.
      </p>
      <H2>Remove Redgres</H2>
      <p>
        There are two ways, and they are very different. Both ask before they begin. Use SSH; the script refuses to run in
        the terminal of the console.
      </p>
      <p>The first takes away only the program. Your databases go on, and installing again brings the console back.</p>
      <Cmd id="remove-app" />
      <Cmd id="install-app" />
      <p>
        The second shows what is on the server and lets you choose. "Everything" deletes all that Redgres made, with all
        data and all backups on this server, and the programs that came with it. What others use stays. Copy a backup
        set and the settings to another place first.
      </p>
      <Cmd id="files-secrets-copy" />
      <Cmd id="remove-everything" />
    </>
  );
}

export function FilesSettings() {
  return (
    <>
      <Lead>
        Where everything lies on this server, which settings you may change, and which files you must not lose.
      </Lead>
      <H2>The program</H2>
      <Terms>
        <Term name={<code>/opt/redgres/current</code>}>The version in use. Points to one of the releases.</Term>
        <Term name={<code>/opt/redgres/releases</code>}>The version that runs, and the two before it.</Term>
        <Term name={<code>/etc/systemd/system/redgres.service</code>}>
          How Linux starts Redgres. Updates write it again, so do not edit it.
        </Term>
      </Terms>
      <H2>The settings files</H2>
      <Terms>
        <Term name={<code>/etc/redgres/redgres.env</code>}>The settings of Redgres. No passwords.</Term>
        <Term name={<code>/etc/redgres/postgres.pass</code>}>The password Redgres uses for PostgreSQL. Secret.</Term>
        <Term name={<><code>/etc/redgres/redis.pass</code>, <code>/etc/redgres/redis.url</code></>}>
          The password Redgres uses for Redis. Secret.
        </Term>
        <Term name={<code>/etc/redgres/secrets/legacy-vault-secret</code>}>
          The key of the vault. Secret, and not to be replaced.
        </Term>
        <Term name={<code>/etc/redgres/redis.conf</code>}>The settings of Redis.</Term>
        <Term name={<code>/etc/postgresql</code>}>
          The settings of PostgreSQL, by version. Redgres wrote the files <code>conf.d/redgres-*.conf</code>.
        </Term>
        <Term name={<code>/etc/pgbouncer/pgbouncer.ini</code>}>The settings of PgBouncer.</Term>
      </Terms>
      <H2>The data</H2>
      <Terms>
        <Term name={<DatabaseFiles />}>All databases. Never change anything there by hand.</Term>
        <Term name={<code>/var/lib/redgres/redis/data</code>}>The data and the users of Redis.</Term>
        <Term name={<code>/var/lib/redgres/redgres.db</code>}>
          The state of the console: owner account, sessions, domain and audit list. It holds no project passwords.
        </Term>
        <Term name={<code>/var/lib/redgres/backups</code>}>The backup sets.</Term>
        <Term name={<code>/var/lib/redgres/secrets</code>}>The tokens for Cloudflare and the login of pgAdmin. Secret.</Term>
        <Term name={<code>/var/log/postgresql</code>}>The logs of PostgreSQL and PgBouncer.</Term>
      </Terms>
      <Cmd id="files-state-size" />
      <H2>Change a setting of Redgres</H2>
      <ol>
        <li>Keep a copy.</li>
        <li>Edit the file. One setting stands on each line, as NAME=value, without spaces around the equals sign.</li>
        <li>Restart the console. If it does not start, its log names the wrong setting.</li>
      </ol>
      <Cmd id="files-env-show" />
      <Cmd id="files-env-save" />
      <Cmd id="files-env-edit" />
      <Cmd id="redgres-restart" />
      <Cmd id="files-env-restore" />
      <H2>Settings you may change</H2>
      <Terms>
        <Term name={<code>REDGRES_SESSION_TTL</code>}>
          After how much time without use you are signed out. From <code>5m</code> to <code>24h</code>, usually{" "}
          <code>12h</code>.
        </Term>
        <Term name={<code>REDGRES_ABSOLUTE_SESSION_TTL</code>}>
          After how much time you are signed out in any case. At most <code>168h</code>, usually <code>24h</code>.
        </Term>
        <Term name={<code>REDGRES_LOG_LEVEL</code>}>
          How much the console logs: <code>debug</code>, <code>info</code>, <code>warn</code> or <code>error</code>.
        </Term>
        <Term name={<code>REDGRES_BACKUP_KEEP</code>}>How many backup sets stay, 1 to 365, usually 7.</Term>
        <Term name={<code>REDGRES_BACKUP_RESTORE_TEST</code>}>
          <code>false</code> turns the restore test off. Databases can then no longer be deleted in the console.
        </Term>
        <Term name={<code>REDGRES_BACKUP_OFFHOST_COMMAND</code>}>
          Your command that copies a backup away. See <DocLink to="backups" />.
        </Term>
        <Term name={<><code>REDGRES_POSTGRES_PUBLIC_HOST</code>, <code>REDGRES_POSTGRES_DIRECT_PORT</code></>}>
          Host and port in the connection URLs, in place of what Redgres would show. Set them only for a PostgreSQL that
          Redgres did not install. They open no port.
        </Term>
        <Term name={<><code>REDGRES_POSTGRES_PROTECTED_DATABASES</code>, <code>REDGRES_POSTGRES_PROTECTED_ROLES</code></>}>
          More names Redgres must never change, separated by commas.
        </Term>
        <Term name={<code>REDGRES_BOOTSTRAP_ALLOW_FROM</code>}>
          Which internet addresses may open the setup address on port 8989, separated by commas. It matters only until
          that is closed. If it is empty, or names a network larger than /24 (/64 for IPv6), the setup address closes 30
          minutes after Redgres has started.
        </Term>
        <Term name={<code>REDGRES_BOOTSTRAP_TTL</code>}>
          Closes the setup address after this time in any case, for example <code>2h</code>. Usually it is not set.
        </Term>
        <Term name={<code>REDGRES_FEATURE_…</code>}>
          Fixes one of the switches for changes to your data, so that the console cannot move it. <code>false</code>{" "}
          forbids it for good. The names end in <code>POSTGRES_ROW_EDIT</code>, <code>POSTGRES_ROW_DELETE</code>,{" "}
          <code>POSTGRES_TRUNCATE</code>, <code>POSTGRES_DROP</code>, <code>REDIS_KEY_EDIT</code> and{" "}
          <code>REDIS_KEY_DELETE</code>.
        </Term>
      </Terms>
      <p>
        Leave all others as they are. <code>REDGRES_BASE_URL</code> and <code>REDGRES_COOKIE_SECURE</code> are written
        when you connect a domain.
      </p>
      <H2>Change a setting of PostgreSQL</H2>
      <p>
        Do not edit the files Redgres wrote. Put your own into a new file in <code>conf.d</code> whose name comes later in
        the alphabet, such as <code>zz-own.conf</code>. The last file wins. Reload, or restart for settings that need it.
      </p>
      <Cmd id="files-postgres" />
      <Cmd id="postgres-settings-errors" />
      <Cmd id="postgres-reload" />
      <H2>Keep the keys somewhere safe</H2>
      <p>
        No backup holds <code>/etc/redgres</code>. Without the vault key, the saved passwords of all databases and Redis
        users are lost after a loss of the server. Pack the directory, fetch it, and delete the file here.
      </p>
      <Cmd id="files-secrets-copy" />
      <Example title="On your own computer">scp root@SERVER:/root/redgres-settings.tar.gz .</Example>
      <Cmd id="files-secrets-delete" />
      <p>
        Put the file into an encrypted place, such as a password manager, and not next to the backups. Do it again when
        you changed settings.
      </p>
    </>
  );
}

export function FirewallPorts() {
  return (
    <>
      <Lead>
        Redgres needs no open port of its own once a domain is connected. Only SSH has to be reachable from outside, and
        PostgreSQL if you open it to other computers. This article shows how to check that, and how to use the firewall{" "}
        <On system="debian">
          UFW. Ubuntu has it. On Debian you install it first, with <code>apt-get install ufw</code>.
        </On>
        <On system="rhel">
          firewalld. Where it is missing, you install it first, with <code>dnf install firewalld</code>.
        </On>
      </Lead>
      <H2>Which port is for whom</H2>
      <div className="doc-table-wrap">
        <table className="doc-table">
          <thead>
            <tr>
              <th scope="col">Port</th>
              <th scope="col">Use</th>
              <th scope="col">Reachable from</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <th scope="row">22</th>
              <td>SSH</td>
              <td>Outside, if the firewall allows it</td>
            </tr>
            <tr>
              <th scope="row">8989</th>
              <td>The console until your domain works, then closed for good</td>
              <td>The address you installed from</td>
            </tr>
            <tr>
              <th scope="row">8790</th>
              <td>The console</td>
              <td>This server</td>
            </tr>
            <tr>
              <th scope="row">5432</th>
              <td>PostgreSQL</td>
              <td>This server, and the computers you let in</td>
            </tr>
            <tr>
              <th scope="row">6432</th>
              <td>PgBouncer</td>
              <td>This server, and the computers you let in</td>
            </tr>
            <tr>
              <th scope="row">6380</th>
              <td>Redis</td>
              <td>This server</td>
            </tr>
            <tr>
              <th scope="row">5050, 5540</th>
              <td>The door to pgAdmin and Redis Insight</td>
              <td>This server</td>
            </tr>
            <tr>
              <th scope="row">5052, 5542</th>
              <td>pgAdmin and Redis Insight themselves</td>
              <td>This server</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p>
        The tunnel makes connections from the server to Cloudflare. That is outgoing traffic, so it needs no open port.
      </p>
      <H2>Check what is open</H2>
      <Cmd id="ports-redgres" />
      <p>
        Every line should show <code>127.0.0.1</code>, except 8989 until your domain works, and 5432 and 6432 while
        access from other computers is open. If they show <code>0.0.0.0</code> or <code>*</code> while{" "}
        <Ui>Settings</Ui> says closed, somebody changed the settings by hand.
      </p>
      <Cmd id="ports-list" />
      <Cmd id="firewall-status" />
      <H2>Turn the firewall on</H2>
      <p>
        <On system="rhel">It may be on already. </On>
        The installation does not turn it on, because that could lock you out. Do it yourself, in this order. Keep the
        present SSH window open and test with a second one before you close it.
      </p>
      <Cmd id="firewall-allow-ssh" />
      <Cmd id="firewall-enable" />
      <On system="rhel">
        <Cmd id="firewall-log" />
      </On>
      <p>
        Many hosting companies have a firewall of their own in their control panel. It works as well, and both can be on.
        Then a port must be allowed in both.
      </p>
      <H2>Add and remove rules</H2>
      <Cmd id="firewall-allow-from" />
      <Cmd id="firewall-numbered" />
      <Cmd id="firewall-delete" />
      <p>
        Do not add rules for 5432 and 6432 yourself. Redgres makes them when you open access, and removes them when you
        close it:{" "}
        <DocLink to="postgres-connect" at="Open access to other computers">
          Open access to other computers
        </DocLink>
        . Never open 6380: Redis does not encrypt.
      </p>
      <H2>If you locked yourself out</H2>
      <p>
        Open the console of your server in the control panel of the hosting company. It works without the network. Sign in
        as root and allow SSH there.
      </p>
      <H2>If Redgres could not close port 8989</H2>
      <p>
        When the setup address closes, Redgres removes its firewall rule too. If that fails after{" "}
        <Ui>Close it now</Ui>, the console says so. After a sign-in at your domain nothing tells you, so look for 8989 in
        the list of rules. The address is closed all the same, because Redgres no longer listens. Remove a rule that is
        left:
      </p>
      <Cmd id="firewall-close-setup" />
    </>
  );
}

export function ServerHealth() {
  return (
    <>
      <Lead>
        Five minutes a month keep a server healthy. Look at the disk, the memory, the updates and the backups. All
        commands here only read, unless they say otherwise.
      </Lead>
      <p>
        <Ui>Live stats</Ui> shows most of this without a command, and says at the top when something runs out.{" "}
        <DocLink to="live-stats" /> explains the numbers.
      </p>
      <H2>Disk</H2>
      <Cmd id="health-disk" />
      <Cmd id="health-disk-large" />
      <Cmd id="postgres-databases-list" />
      <p>
        PostgreSQL stops when the disk is full, and a restore test needs room too. Act early: lower the limit of the logs
        in <Ui>Settings</Ui>, remove what nothing needs under <Ui>Updates and clean-up</Ui>, keep fewer backups, or get a
        bigger disk. <DocLink to="disk-space" /> shows each step.
      </p>
      <Cmd id="logs-size" />
      <Cmd id="backup-size" />
      <H2>Memory</H2>
      <Cmd id="health-memory" />
      <Cmd id="health-processes" />
      <Cmd id="health-oom" />
      <p>
        When memory runs out, Linux ends a program, often the largest one, which is PostgreSQL. It starts again, but all
        connections are lost. Then the server needs more memory or fewer programs. On a server with less than about 2 GB,
        the installation gives PostgreSQL and Redis small limits.
      </p>
      <H2>Processor</H2>
      <Cmd id="health-load" />
      <Cmd id="health-processors" />
      <Cmd id="health-processes-cpu" />
      <p>
        If PostgreSQL stands at the top, look at what it is doing. Often one query without an index is the reason.
      </p>
      <Cmd id="postgres-running" />
      <H2>Updates</H2>
      <p>
        <Ui>Updates and clean-up</Ui> shows what is waiting, and installs it. <DocLink to="updates" /> explains each choice.
      </p>
      <Cmd id="health-updates-list" />
      <Cmd id="health-restart-needed" />
      <H2>Clock</H2>
      <p>
        A wrong clock breaks certificates, the sign-in and the order of backups. The system sets it by itself.
      </p>
      <Cmd id="health-time" />
      <H2>Once a month</H2>
      <ol>
        <li>
          Look at <Ui>Health and backups</Ui>: all services, last backup, last restore test, copy on another server.
        </li>
        <li>Look at the disk and install the updates.</li>
        <li>
          Look through <Ui>Audit</Ui> and at who signed in over SSH.
        </li>
        <li>
          Look at <Ui>Security overview</Ui>.
        </li>
        <li>Once a quarter, restore a backup on a test server.</li>
      </ol>
      <Cmd id="ssh-sign-ins" />
    </>
  );
}

export function DiskSpace() {
  return (
    <>
      <Lead>
        Logs, the audit log and backups grow every day. Each has a limit, so that they do not fill the disk. Your
        databases have none: they take what your data needs.
      </Lead>
      <H2>What is kept where</H2>
      <Terms>
        <Term name="Server logs">
          1 GB together, unless you choose otherwise. They lie in <code>/var/log</code>.
        </Term>
        <Term name="Audit log">
          1 year, unless you choose otherwise, and never more than 100,000 entries. It is part of the state of the console,{" "}
          <code>/var/lib/redgres/redgres.db</code>.
        </Term>
        <Term name="Backups">
          Usually the newest 7 sets, in <code>/var/lib/redgres/backups</code>.
        </Term>
        <Term name="Logs of the containers">
          At most 30 MB each for Redis, pgAdmin and Redis Insight. Docker keeps them in{" "}
          <code>/var/lib/docker/containers</code>.
        </Term>
      </Terms>
      <H2>Change a limit</H2>
      <Terms>
        <Term name="Server logs and audit log">
          Go to <Ui>Settings</Ui>, <Ui>Logs and records</Ui>, and choose. More is saved at once. Less deletes the oldest records
          for good, so it asks for your Redgres password.
        </Term>
        <Term name="Backups">
          Set <code>REDGRES_BACKUP_KEEP</code> to the number of sets. The next backup deletes the older ones. See{" "}
          <DocLink to="files-settings" at="Change a setting of Redgres">
            Change a setting of Redgres
          </DocLink>
          .
        </Term>
        <Term name="Containers">Their limit is fixed. When a log is full, the oldest part of it goes.</Term>
      </Terms>
      <H2>How the server logs are shortened</H2>
      <p>
        A job looks at them every hour, and right after you change the limit. Half of the limit is for the journal of the
        system, 32 MB of it for what Redgres itself writes, a quarter for PostgreSQL and PgBouncer, and a quarter for the
        files{" "}
        <On system="debian">
          <code>syslog</code>, <code>auth.log</code> and <code>kern.log</code>
        </On>
        <On system="rhel">
          <code>messages</code>, <code>secure</code>, <code>cron</code> and <code>maillog</code>
        </On>
        . The system writes these files only if <code>rsyslog</code> is installed. When one of the three is over its share,
        its oldest lines go, also while the others have room.
      </p>
      <p>
        Between two runs the logs can grow past the limit. If they do that every day, find out who writes so much:{" "}
        <DocLink to="logs" />.
      </p>
      <H2>If the disk is full</H2>
      <p>
        PostgreSQL stops, and Redis can no longer save. Nothing is lost yet, if you make room the right way.
      </p>
      <ol>
        <li>Look how full the disk is, and what takes the space.</li>
        <li>
          Clean up under <Ui>Updates and clean-up</Ui>, and shorten the logs. Both are safe. If the console does not answer
          any more, the commands below do it.
        </li>
        <li>
          If the backups are the largest part, keep fewer of them, and copy them to another server:{" "}
          <DocLink to="backups" at="Copy the backups off this server">
            Copy the backups off this server
          </DocLink>
          .
        </li>
        <li>If the databases are the largest part, get a bigger disk from your hosting company.</li>
        <li>When there is room again, start PostgreSQL if it stopped.</li>
      </ol>
      <p>
        Never delete files below <DatabaseFiles />, whatever their names say. <code>pg_wal</code> is not a
        log to read: without it the databases do not start.
      </p>
      <Cmd id="health-disk" />
      <Cmd id="health-disk-large" />
      <Cmd id="health-packages-clean" />
      <Cmd id="health-packages-unused" />
      <Cmd id="logs-tidy" />
      <Cmd id="postgres-start" />
    </>
  );
}

export function ExpertTools() {
  return (
    <>
      <Lead>
        pgAdmin and Redis Insight are complete tools for PostgreSQL and Redis. Use them for what this console leaves out:
        your own SQL, the structure of tables, or special types of Redis values.
      </Lead>
      <H2>Open a tool</H2>
      <ol>
        <li>
          Connect a domain first. Without one the page of the tool says that it has no address yet.
        </li>
        <li>
          Go to <Ui>pgAdmin</Ui>, below PostgreSQL, or to <Ui>Redis Insight</Ui>, below Redis, and choose{" "}
          <Ui>Open pgAdmin</Ui> or <Ui>Open Redis Insight</Ui>. A new tab opens.
        </li>
        <li>If Cloudflare asks for your e-mail address, sign in as you do for the console.</li>
      </ol>
      <p>
        The link works once and for one minute, so a bookmark does not help. Always go through the console.
      </p>
      <H2>Connect pgAdmin to a database</H2>
      <p>pgAdmin starts empty. You tell it once where the database is, and it keeps that.</p>
      <ol>
        <li>
          In pgAdmin choose <Ui>Add New Server</Ui> and give it any name.
        </li>
        <li>
          Under <Ui>Connection</Ui> enter the host <code>127.0.0.1</code> and the port <code>5432</code>. pgAdmin stands
          on the same server, so this is right although you see it in your browser.
        </li>
        <li>
          Enter the name of your database as <Ui>Maintenance database</Ui>, and its user and password from the page{" "}
          <Ui>Databases</Ui>. pgAdmin can then do in that database what your application can do, and nothing elsewhere.
        </li>
      </ol>
      <p>For your own SQL, psql on the server works without pgAdmin:</p>
      <Cmd id="postgres-shell" />
      <p>
        <code>\c DATABASE</code> goes to a database, <code>\dt</code> lists its tables, <code>\q</code> leaves. pgAdmin on
        your own computer works too, once you{" "}
        <DocLink to="postgres-connect" at="Open access to other computers">
          open access
        </DocLink>{" "}
        to it, or{" "}
        <DocLink to="postgres-connect" at="Through an SSH tunnel">
          through an SSH tunnel
        </DocLink>
        .
      </p>
      <H2>Connect Redis Insight to Redis</H2>
      <p>
        Redis Insight runs in the same Docker network as Redis, so it uses another host and port than your applications.
        Add a database with the host <code>redgres-redis</code> and the port <code>6379</code>. Sign in with a Redis ACL
        user. It then sees and changes only what this user may.
      </p>
      <H2>The login of pgAdmin</H2>
      <p>
        You need it rarely, because the console signs you in. <Ui>Reveal login</Ui> on the page <Ui>pgAdmin</Ui> shows the
        e-mail address, the password and the master password. The master password protects what you save in pgAdmin.
      </p>
      <H2>If a tool does not open</H2>
      <Terms>
        <Term name="Nothing happens">
          The browser blocked the new tab. Allow pop-ups for this site, then try again.
        </Term>
        <Term name="“Open this tool from the Redgres console.”">
          The sign-in of the tool is over, or you used its address directly. Open it from its page in the console.
        </Term>
        <Term name="An error page of Cloudflare">Look at the tunnel and at the container.</Term>
      </Terms>
      <Cmd id="services-containers" />
      <Cmd id="logs-pgadmin" />
      <Cmd id="logs-redisinsight" />
      <H2>Be careful</H2>
      <p>
        These tools do not know the safety nets of Redgres. There is no review, no typed name and no check for a backup.
        What you do there does not stand in the audit list either.
      </p>
    </>
  );
}

export function Audit() {
  return (
    <>
      <Lead>
        The page <Ui>Audit</Ui> lists what was done in this console: sign-ins, passwords shown, databases created, rows
        changed. It helps when you ask “when did this change?” or “was that me?”.
      </Lead>
      <H2>Read the list</H2>
      <Terms>
        <Term name="When">In UTC, not in your time zone.</Term>
        <Term name="Who and from where">
          The address of the browser or the program. Through SSH it is <code>127.0.0.1</code>.
        </Term>
        <Term name="Who, when it was no person">
          <Ui>API key</Ui> and a name: a script or an assistant did it with that key. See <DocLink to="api-keys" />.
        </Term>
        <Term name="What and on what">The action in plain words, and the database, user or key it concerned.</Term>
        <Term name="Outcome">Whether it worked, failed or was refused.</Term>
      </Terms>
      <p>
        The newest 50 stand first. <Ui>Older</Ui>, <Ui>Newer</Ui> and <Ui>Newest</Ui> move through the rest.
      </p>
      <H2>What it does not hold</H2>
      <ul>
        <li>Passwords, values of rows, and values of Redis keys.</li>
        <li>What an API key only read. Its first use from each address is listed, up to 20 addresses in a day.</li>
        <li>What you type in the terminal. Only that it was opened and ended.</li>
        <li>What somebody does with psql, pgAdmin, Redis Insight or in an application.</li>
      </ul>
      <p>
        Entries stay for a year, unless you choose a shorter time: <DocLink to="disk-space" />.
      </p>
      <H2>Find the reason of a failure</H2>
      <p>
        <Ui>Copy request ID</Ui> copies a number that also stands in the log of the console. Open <Ui>Logs</Ui>, choose{" "}
        <LogName id="redgres" />, and search for it.
      </p>
      <Cmd id="logs-redgres" />
      <H2>If you see something you did not do</H2>
      <ol>
        <li>Change your Redgres password. That ends every other session and every API key.</li>
        <li>
          Look at who may sign in, under <Ui>Domain &amp; Network</Ui>.
        </li>
        <li>Turn the terminal off. The new password alone does not end a shell that is open.</li>
        <li>Look at the SSH sign-ins.</li>
        <li>Rotate the passwords that were shown.</li>
      </ol>
      <Cmd id="terminal-off" />
      <Cmd id="ssh-sign-ins" />
    </>
  );
}
