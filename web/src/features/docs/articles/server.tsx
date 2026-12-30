import { logNames } from "../../logs/sources";
import { Cmd, DatabaseFiles, DocLink, Example, H2, Lead, On, Term, Terms, Ui } from "../articleParts";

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
        these articles. Both put the command at the prompt and do not run it. Read it, replace the words in capitals,
        then press <kbd>Enter</kbd>.
      </p>
      <H2>What happens when you leave</H2>
      <Terms>
        <Term name="Another page of the console">The terminal stays open. Go back to it without the password.</Term>
        <Term name="The connection breaks">
          Redgres connects again by itself for two minutes. After that it asks for the password. The shell goes on.
        </Term>
        <Term name="You reload the page or open another tab">
          It asks for the password, and <Ui>Reconnect</Ui> goes on with the same shell.
        </Term>
        <Term name="You type nothing for 30 minutes">
          The screen is covered. The password opens it, and the shell goes on.
        </Term>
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
        If you created your account on the setup address, your password was not encrypted on its way. Change it once
        your domain works.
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
        take the lines you see. All times are in UTC.
      </p>
      <H2>What each log tells you</H2>
      <Terms>
        <Term name={<LogName id="redgres" />}>
          The console: its start, requests that failed, changes of the domain. The request ID from an error message or
          from <Ui>Audit</Ui> leads to the right line.
        </Term>
        <Term name={<LogName id="backup" />}>
          The steps of each backup. The last line says that the backup succeeded, or names the step that failed.
        </Term>
        <Term name={<LogName id="terminal" />}>When the terminal was opened, refused and ended.</Term>
        <Term name={<LogName id="tunnel" />}>
          The connection to Cloudflare. “Registered tunnel connection” is good. Single lines about a lost connection
          that is made again are normal.
        </Term>
        <Term name={<LogName id="certificates" />}>
          Quiet for weeks. A line that a certificate is not due for renewal is good. Errors matter only if they repeat.
        </Term>
        <Term name={<LogName id="postgres" />}>
          “checkpoint starting” and “checkpoint complete” are normal. ERROR is a statement of an application that
          failed, such as a duplicate value; the application has to deal with it. FATAL is a connection that was
          refused, often a wrong password. PANIC is a serious fault of the server.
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
        <Term name={<LogName id="redisinsight" />}>
          One line for each request. Read it when Redis Insight does not open.
        </Term>
        <Term name={<LogName id="system" />}>
          All services of this server in one log. Use it when you do not know where to look, with a short time.
        </Term>
        <Term name={<LogName id="kernel" />}>
          Disks, memory, network. “Out of memory: Killed process” means that Linux ended a program. “I/O error” means
          that a disk may be failing.
        </Term>
        <Term name={<LogName id="sign-ins" />}>
          SSH. Failed attempts from strange addresses come all day on every server. An “Accepted” line you cannot
          explain is an alarm.
        </Term>
        <Term name={<LogName id="firewall" />}>
          What the firewall blocked. Many lines are normal. Empty when the firewall is off.
          <On system="rhel">
            {" "}
            firewalld writes these lines only after you tell it to, see{" "}
            <DocLink to="firewall-ports" at="Turn the firewall on" />.
          </On>
        </Term>
        <Term name={<LogName id="packages" />}>
          What was installed and updated, and when. Compare it with the time a problem began.
        </Term>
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
        <Ui>Live stats</Ui> shows how busy this server is, what uses it, and what is about to run out. The numbers are
        new every two seconds.
      </Lead>
      <H2>The last hour</H2>
      <p>
        Four charts stand under each other and share one time. Point at any of them: the line runs through all four, and
        the numbers on the right are then those of that moment. So you see whether the processor was busy because the
        disk was, or because somebody loaded a lot of data.
      </p>
      <Terms>
        <Term name="Processor">How much of all cores together is in use.</Term>
        <Term name="Memory">
          What programs need. What Linux only borrows for files does not count, because it gives it back.
        </Term>
        <Term name="Network">
          What this server received stands above the line, what it sent below. <Ui>This server</Ui> has the total since
          it started.
        </Term>
        <Term name="Disk activity">What was read stands above the line, what was written below.</Term>
      </Terms>
      <p>
        With the keyboard, go to the row of times with <kbd>Tab</kbd>. The arrow keys move the moment,{" "}
        <kbd>Page Up</kbd> and <kbd>Page Down</kbd> move it by five minutes, and <kbd>Esc</kbd> goes back to now. All
        times are in UTC, like those of the logs and the audit log. So you can look up in <DocLink to="logs" /> what
        happened at a peak.
      </p>
      <p>
        A peak is no fault. A processor that is busy for a long time, or a memory that fills up more every day, is one.
        The page says so at the top when it happens.
      </p>
      <H2>What uses the server</H2>
      <p>
        Every service of Redgres has a row of its own, with its share of the whole processor and its memory.{" "}
        <Ui>Everything else</Ui> is the system and every program that does not belong to Redgres. If that is the largest
        row, look at <Ui>Busiest processes</Ui> below. It names each program and the account it runs as.
      </p>
      <p>
        If PostgreSQL is busy, one slow query is often the reason. The page <Ui>Activity</Ui> shows what it is doing,
        and can stop it. See <DocLink to="postgres-slow" />.
      </p>
      <H2>Memory</H2>
      <p>
        Up to about 90% is normal for a server that is well used. When nothing is left, Linux ends a program, and often
        that is PostgreSQL. More memory from your hosting company helps for good. Swap helps with short peaks only.
      </p>
      <p>
        Linux also uses memory that is left over: it keeps copies of files there, because reading them again is faster.
        The chart does not count these copies, because every program gets their place as soon as it needs it.{" "}
        <Ui>Free up space</Ui> gives it back at once, and the chart stays the same.
      </p>
      <p>
        A new installation gives PostgreSQL a quarter of the memory for its copies of data, and Redis at most another
        quarter. Below about 2 GB it is an eighth each. What PostgreSQL gets is in <code>redgres-memory.conf</code>, in
        the folder <code>conf.d</code> of its settings, and counts after a restart of PostgreSQL. For Redis see{" "}
        <DocLink to="redis-keys" />.
      </p>
      <p>
        PostgreSQL shares a part of its memory between its processes. The row counts that part once, the list of
        processes counts it for each of them, so the two do not add up.
      </p>
      <H2>Free up memory and disk</H2>
      <ol>
        <li>
          Choose <Ui>Free up space</Ui> at the top of the page. The window shows the memory that holds copies of files,
          and what nothing needs on the disk, each with its size. If there is nothing to choose, it says why. Memory can
          be freed once in ten minutes, and the window says when that is possible again.
        </li>
        <li>Remove the check from what should stay, and enter your Redgres password.</li>
        <li>
          Choose <Ui>Free up</Ui>. The page shows how it goes on, and then how much was freed.
        </li>
      </ol>
      <p>
        No program is stopped, and databases, backups, logs and settings are not touched. After you freed memory,
        databases read from the disk and are slower for a while, until Linux has its copies again. So do this when you
        need it, not every day. <Ui>Make room</Ui> in the warning about a full disk leaves the memory out, because it
        makes no room there. If programs themselves fill the memory, it does not help: the list above shows which one it
        is. <DocLink to="updates" /> explains each part on the disk.
      </p>
      <H2>Load and waiting</H2>
      <p>
        <Ui>Load</Ui> is three numbers: how much work wanted to run in the last 1, 5 and 15 minutes. As long as they
        stay below the number of cores, nothing has to wait.
      </p>
      <Terms>
        <Term name="Waits for the disk">
          Above about 20% for a long time, the disk is too slow for the work. Often a missing index makes PostgreSQL
          read far too much.
        </Term>
        <Term name="Waits for its host">
          Your server shares a machine with others, and they take processor time from it. You cannot change that here.
          Above about 10% for days, ask your hosting company.
        </Term>
      </Terms>
      <H2>If a number is missing</H2>
      <p>
        <Ui>Not measured</Ui> means that the system does not tell Redgres. This happens in containers and on some small
        virtual servers, and it is no fault. The last hour is kept in memory only, so after a restart of the console the
        charts begin anew.
      </p>
      <p>
        Redgres reads the names of programs, never what was typed behind them, because some programs get passwords that
        way.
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
        <Ui>Overview</Ui> shows the services with a word for each. <Ui>Reachable</Ui> is good. <Ui>Unavailable</Ui>{" "}
        means that Redgres got no answer. <Ui>Not set up</Ui> means that it was never installed, which is no fault. On
        the server, these two commands show the same.
      </p>
      <p>
        To restart one, go to <Ui>Updates and clean-up</Ui>, <Ui>Restart</Ui>. The commands below do the same, and help
        when the console is not there.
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
              <td>Redis for some seconds, or longer when it holds many GB. The data stays</td>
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
      <p>If it was stopped, restarting by this name may find nothing. Then start it with its version:</p>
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
          Restarting again and again without reading does not help. PostgreSQL and Redis try it by themselves, and come
          back when the reason is gone. With other services systemd stops trying after a few failures.
        </li>
      </ol>
      <Cmd id="services-failed" />
      <Cmd id="health-disk" />
    </>
  );
}

export function Updates() {
  return (
    <>
      <Lead>
        The page <Ui>Updates and clean-up</Ui> shows what is waiting on this server, installs it, makes room and
        restarts things. Nothing happens before you say so, and each action asks for your Redgres password.
      </Lead>
      <H2>What is waiting</H2>
      <p>
        Redgres looks once a day and after an upgrade. <Ui>Look again</Ui> asks at once. The list shows each package
        with the version it has and the one it would get. Exactly these versions are installed. If something changed
        since you looked, nothing is installed and you see the new list.
      </p>
      <H2>Update Redgres</H2>
      <ol>
        <li>
          Read <Ui>Before you upgrade</Ui>. It has what you must know or do, from every version between yours and the
          new one. <Ui>What is new</Ui> stands below it. If the notes cannot be shown, the page links to them.
        </li>
        <li>
          Make a backup. <DocLink to="backups" /> shows how.
        </li>
        <li>
          Choose <Ui>Upgrade to</Ui> with the new version. The console is away for about a minute, and the page comes
          back by itself.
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
        <Ui>Security only</Ui> leaves out the rest. PostgreSQL, PgBouncer, Docker and cloudflared do not say which of
        their updates are for security, so those are never marked. Install them soon as well.
      </p>
      <p>
        Updates of PostgreSQL, PgBouncer, Docker and Redis restart what they update. They stand apart and are not
        chosen, so that a database never goes down by surprise. Tick the box in a quiet hour, after a backup. PostgreSQL
        stays within its version: it never goes from 18 to 19.
      </p>
      <p>
        Redis runs in a container and is in the list all the same. It gets the patch that your version of Redgres was
        tested with, so upgrade Redgres first. Its keys and users stay. It is away while it starts again and loads its
        data: some seconds, or longer when it holds many GB. If a backup is running, Redis is updated when it is done.
        It stays in its series: 8.2 never becomes 8.12.
      </p>
      <p>
        pgAdmin and Redis Insight are not in the list, because they change with Redgres. Do not change the images of
        these three yourself: Redgres is tested with the ones it installs.
      </p>
      <p>
        <Ui>Held back</Ui> means that the system does not install a package now, for example because somebody fixed its
        version. Redgres leaves it alone.
      </p>
      <H2>Clean up</H2>
      <Terms>
        <Term name="Downloaded packages">Installation files that are not needed any more. Often the largest part.</Term>
        <Term name="Unused packages">
          Old kernels and what came along with a program that is gone. The kernel that runs stays.
        </Term>
        <Term name="Old images">
          Earlier versions of Redis, pgAdmin and Redis Insight. An image of these three that you loaded yourself counts
          too, if no container uses it. All others stay.
        </Term>
        <Term name="Crash reports">What the system wrote down about programs that crashed.</Term>
      </Terms>
      <p>
        Databases, backups, logs and settings are never touched. <DocLink to="disk-space" /> shows how to limit logs and
        backups.
      </p>
      <H2>Restart a service or the server</H2>
      <p>
        A service that still runs the version from before an update says so, and PostgreSQL when it has settings that
        count from its next start. So does the server when a new kernel waits. Restarting the server takes everything
        away for a minute or two. The page waits and shows the result. It refuses a second restart within ten minutes,
        so that you can always get in.
      </p>
      <p>
        If a backup is running, PostgreSQL, Redis and the server restart when it is done. After 30 minutes the page
        gives up and says so. Then try again later, or stop the backup on <Ui>Backup and restore</Ui>.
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
        <Term name="Redis could not be updated">
          The version from before runs again, with all keys and users. The output says why. If Docker Hub did not
          answer, nothing was installed: try again later, or leave out Redis for now.
        </Term>
        <Term name="The version from before did not come back either">
          Applications may get no answer from Redis, but its data is still on the disk. Read the output first. If it
          says that the disk is full, make room. Then choose <Ui>Look again</Ui>: the server tries once more to bring
          Redis back.
        </Term>
        <Term name="Redis cannot read its data">
          It does not start until its data is repaired, or restored from a backup. See{" "}
          <DocLink to="redis-restart" at="If Redis cannot read its data">
            If Redis cannot read its data
          </DocLink>
          .
        </Term>
        <Term name="Whether Redis needs an update is not known">
          Redis was too slow to answer, or it does not run, or no look has worked since the upgrade of Redgres. Choose{" "}
          <Ui>Look again</Ui>. If the page still says it, restart Redis on the same page. If Redis is not in that list,
          start it:
        </Term>
      </Terms>
      <Cmd id="redis-start" />
      <Terms>
        <Term name="Redis has a newer version, which has to wait">
          A Redgres before 1.3.0 installed this Redis. It keeps its users only in memory, so a restart deletes all of
          them except <code>default</code>. Do not restart Redis, and do not make its container again, before you have
          used this command once. It puts the users into a file and checks each of them before and after. Then choose{" "}
          <Ui>Look again</Ui>, and the update is in the list.
        </Term>
      </Terms>
      <Cmd id="redis-acl-persist" />
      <Terms>
        <Term name="Redis has a newer version, which Redgres does not install">
          Somebody changed its container, its settings or the file <code>/etc/redgres/redis-compose.yml</code>. Take
          that back and choose <Ui>Look again</Ui>. If you need the change, make a backup and write the newest version
          of your series into the line <code>image:</code> of that file, such as <code>redis:8.2.x</code> without the
          part after <code>@</code>. Then use the command <Ui>Start Redis</Ui> from above.
        </Term>
        <Term name="The helper is missing or does not begin">
          A small program on the server does the work. Look whether it is there, and start it. If it is missing, install
          the same version of Redgres again.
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
        database. The patch of Redis comes only with the page.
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
        If the console does not start afterwards, the old version cannot read the newer state. Update again to come
        back.
      </p>
      <H2>Remove Redgres</H2>
      <p>
        There are two ways, and they are very different. Both ask before they begin. Use SSH; the script refuses to run
        in the terminal of the console.
      </p>
      <p>The first takes away only the program. Your databases go on, and installing again brings the console back.</p>
      <Cmd id="remove-app" />
      <Cmd id="install-app" />
      <p>
        The second shows what is on the server and lets you choose. "Everything" deletes all that Redgres made, with all
        data and all backups on this server, and the programs that came with it. What others use stays. Download a
        backup first.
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
        <Term
          name={
            <>
              <code>/etc/redgres/redis.pass</code>, <code>/etc/redgres/redis.url</code>
            </>
          }
        >
          The password Redgres uses for Redis. Secret.
        </Term>
        <Term name={<code>/etc/redgres/secrets/legacy-vault-secret</code>}>
          The key of the vault. Secret, and not to be replaced.
        </Term>
        <Term name={<code>/etc/redgres/copies</code>}>
          Where the copies of the backups go, with the key of that place and the password of the copies. Secret, and
          only root can look into it.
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
        <Term name={<code>/var/lib/redgres/backups</code>}>The backups, one folder for each.</Term>
        <Term name={<code>/var/lib/redgres/secrets</code>}>
          The tokens for Cloudflare, the login of pgAdmin, and where the alerts go. Secret.
        </Term>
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
        <Term name={<code>REDGRES_BACKUP_KEEP</code>}>
          For how many days with a backup one stays, 1 to 365, usually 7. It counts only until you save a choice under{" "}
          <Ui>Automatic backups</Ui> on the page <Ui>Backup and restore</Ui>.
        </Term>
        <Term name={<code>REDGRES_BACKUP_RESTORE_TEST</code>}>
          <code>false</code> turns the restore test off. Databases can then no longer be deleted in the console.
        </Term>
        <Term name={<code>REDGRES_BACKUP_OFFHOST_COMMAND</code>}>
          Your command that copies a backup away. See <DocLink to="backups" />.
        </Term>
        <Term
          name={
            <>
              <code>REDGRES_POSTGRES_PUBLIC_HOST</code>, <code>REDGRES_POSTGRES_DIRECT_PORT</code>
            </>
          }
        >
          Host and port in the connection URLs, in place of what Redgres would show. Set them only for a PostgreSQL that
          Redgres did not install. They open no port.
        </Term>
        <Term
          name={
            <>
              <code>REDGRES_POSTGRES_PROTECTED_DATABASES</code>, <code>REDGRES_POSTGRES_PROTECTED_ROLES</code>
            </>
          }
        >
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
        <Term name={<code>REDGRES_PROXY_ACCOUNT</code>}>
          The account of your own proxy in front of the console, such as nginx. Leave it out when PHP or another program
          of your websites runs under the same account. See{" "}
          <DocLink to="connect-domain" at="With DNS elsewhere">
            With DNS elsewhere
          </DocLink>
          .
        </Term>
      </Terms>
      <p>
        Leave all others as they are. <code>REDGRES_BASE_URL</code> and <code>REDGRES_COOKIE_SECURE</code> are written
        when you connect a domain.
      </p>
      <H2>Change a setting of PostgreSQL</H2>
      <p>
        Do not edit the files Redgres wrote. Put your own into a new file in <code>conf.d</code> whose name comes later
        in the alphabet, such as <code>zz-own.conf</code>. The last file wins. Reload, or restart for settings that need
        it.
      </p>
      <Cmd id="files-postgres" />
      <Cmd id="postgres-settings-errors" />
      <Cmd id="postgres-reload" />
      <H2>Keep the keys somewhere safe</H2>
      <p>
        A backup that you download has the vault key in it, and so has every copy that Redgres sends away. The backups
        on this server do not, and neither do copies that a command of yours sends away. Without the key nobody can read
        the saved passwords of the databases and Redis users. So if you keep neither a downloaded backup nor a copy from
        Redgres elsewhere, pack this directory, fetch it, and delete the file here.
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
              <th scope="row">5052</th>
              <td>pgAdmin itself. Redis Insight has no port of its own, only the console can open it</td>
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
        access from other computers is open. If they show <code>0.0.0.0</code> or <code>*</code> while <Ui>Settings</Ui>{" "}
        says closed, somebody changed the settings by hand.
      </p>
      <Cmd id="ports-list" />
      <Cmd id="firewall-status" />
      <p>
        SSH is open to everybody who tries. <DocLink to="ssh-keys" /> shows how to let in only who has your key.
      </p>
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
      <p>From then on the firewall closes two more things, unless a rule allows them:</p>
      <ul>
        <li>
          <strong>Port 8989</strong>, if you still open the console there. Allow it for your own address with the first
          command of the next section, or use the console{" "}
          <DocLink to="troubleshooting" at="The console">
            through SSH
          </DocLink>
          .
        </li>
        <li>
          <strong>PostgreSQL</strong>, if it is open to other computers. Redgres adds its rules within an hour. This
          does it at once:
        </li>
      </ul>
      <Cmd id="firewall-redgres-rules" />
      <p>
        Many hosting companies have a firewall of their own in their control panel. It works as well, and both can be
        on. Then a port must be allowed in both.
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
        Open the console of your server in the control panel of the hosting company. It works without the network. Sign
        in as root and allow SSH there.
      </p>
      <H2>If Redgres could not close port 8989</H2>
      <p>
        When the setup address closes, Redgres removes its firewall rule too. If that fails after <Ui>Close it now</Ui>,
        the console says so. After a sign-in at your domain nothing tells you, so look for 8989 in the list of rules.
        The address is closed all the same, because Redgres no longer listens. Remove a rule that is left:
      </p>
      <Cmd id="firewall-close-setup" />
    </>
  );
}

export function SshKeys() {
  return (
    <>
      <Lead>
        On the internet programs try passwords on SSH all day. With a key there is nothing left to guess. Redgres itself
        does not use SSH, so nothing in this console changes. Go in this order, and keep the SSH window that you have
        now open until the end.
      </Lead>
      <H2>What you need</H2>
      <ul>
        <li>Your own computer with the program ssh. Windows, macOS and Linux have it.</li>
        <li>
          A second way in, for the day something goes wrong: the console of your server in the control panel of the
          hosting company. It works without SSH and asks for the password of the server. Open it once now and look
          whether it lets you in.
        </li>
        <li>
          If you sign in with another name than root, write that name in place of root below. Closing SSH to passwords
          needs root: this page says where to type <code>sudo -i</code> first.
        </li>
      </ul>
      <H2>Make a key and bring it to the server</H2>
      <p>
        If SSH already lets you in without asking for the password of the server, you have a key. Go on with the next
        step.
      </p>
      <Example title="On your own computer: make a key">ssh-keygen -t ed25519</Example>
      <p>
        Press Enter when it asks for a place. If it says that the file exists, you have a key already: answer n and go
        on. The password it asks for protects the key on your computer. <code>id_ed25519</code> never leaves your
        computer, and <code>id_ed25519.pub</code> is the part for the server.
      </p>
      <Example title="On your own computer: bring it to the server">
        {
          'cat ~/.ssh/id_ed25519.pub | ssh root@SERVER "umask 077; mkdir -p ~/.ssh; echo >> ~/.ssh/authorized_keys; cat >> ~/.ssh/authorized_keys"'
        }
      </Example>
      <p>
        On Windows type both in PowerShell. SERVER is the address of your server. This asks for its password for the
        last time. The key then stands in the list of the name you sign in with. Look there on the server, before any{" "}
        <code>sudo -i</code>, which would show the list of root:
      </p>
      <Cmd id="ssh-keys-list" />
      <H2>Try the key</H2>
      <p>Leave the first window open and open a second one.</p>
      <Example title="On your own computer: sign in with the key only">
        ssh -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no root@SERVER
      </Example>
      <p>
        It has to let you in. If it answers <code>Permission denied</code>, stop here: the server does not know your key
        yet, and without passwords you would be locked out.
      </p>
      <H2>Close SSH to passwords</H2>
      <p>
        From here on the commands on the server need root. If you signed in with another name, type <code>sudo -i</code>{" "}
        first.
      </p>
      <Cmd id="ssh-passwords-close" />
      <p>
        The first line writes a file of its own. SSH takes the first answer that it reads, so the name begins with 00:
        many hosting companies leave a file <code>50-cloud-init.conf</code> that allows passwords, and that one would
        win over a later one. The second line looks for mistakes and loads the file only when there are none.
        Connections that are open stay open.
      </p>
      <H2>Check it</H2>
      <Cmd id="ssh-passwords-now" />
      <p>
        <code>passwordauthentication</code> and <code>kbdinteractiveauthentication</code> have to say no. If one says
        yes, see which file decides it:
      </p>
      <Cmd id="ssh-passwords-who" />
      <p>
        The line <code>Include</code> has to be there and above the others. If it is missing, write{" "}
        <code>Include /etc/ssh/sshd_config.d/*.conf</code> as the first line of <code>/etc/ssh/sshd_config</code> and
        load it again. Then try from your own computer what a stranger would try:
      </p>
      <Example title="On your own computer: sign in without the key">
        ssh -o PubkeyAuthentication=no root@SERVER
      </Example>
      <p>
        It has to answer <code>Permission denied</code> and must not ask for a password. Sign in with the key in a new
        window once more, and only then close the first one.
      </p>
      <H2>If you locked yourself out</H2>
      <p>
        Open the console of your server in the control panel of the hosting company and sign in there with the password.
        If that is not root, type <code>sudo -i</code>. The page <Ui>Terminal</Ui> works too if it is turned on, and is
        root already. This allows passwords again:
      </p>
      <Cmd id="ssh-passwords-open" />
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
        <DocLink to="live-stats" /> explains the numbers. Redgres can also write to you: <DocLink to="alerts" />.
      </p>
      <H2>Disk</H2>
      <Cmd id="health-disk" />
      <Cmd id="health-disk-large" />
      <Cmd id="postgres-databases-list" />
      <p>
        PostgreSQL stops when the disk is full, and a restore test needs room too. Act early: lower the limit of the
        logs in <Ui>Settings</Ui>, remove what nothing needs under <Ui>Updates and clean-up</Ui>, keep fewer backups, or
        get a bigger disk. <DocLink to="disk-space" /> shows each step.
      </p>
      <Cmd id="logs-size" />
      <Cmd id="backup-size" />
      <H2>Memory</H2>
      <Cmd id="health-memory" />
      <Cmd id="health-processes" />
      <Cmd id="health-oom" />
      <p>
        When memory runs out, Linux ends a program, often the largest one, which is PostgreSQL. It starts again, but all
        connections are lost. Then the server needs more memory or fewer programs. On a server with less than about 2
        GB, the installation gives PostgreSQL and Redis small limits.
      </p>
      <H2>Processor</H2>
      <Cmd id="health-load" />
      <Cmd id="health-processors" />
      <Cmd id="health-processes-cpu" />
      <p>If PostgreSQL stands at the top, look at what it is doing. Often one query without an index is the reason.</p>
      <Cmd id="postgres-running" />
      <H2>Updates</H2>
      <p>
        <Ui>Updates and clean-up</Ui> shows what is waiting, and installs it. <DocLink to="updates" /> explains each
        choice.
      </p>
      <Cmd id="health-updates-list" />
      <Cmd id="health-restart-needed" />
      <H2>Clock</H2>
      <p>A wrong clock breaks certificates, the sign-in and the order of backups. The system sets it by itself.</p>
      <Cmd id="health-time" />
      <H2>Once a month</H2>
      <ol>
        <li>
          Look at <Ui>Overview</Ui> for the services, and at <Ui>Backup and restore</Ui> for the last backup, its
          restore test and the copy outside this server.
        </li>
        <li>Look at the disk and install the updates.</li>
        <li>
          Look through <Ui>Audit</Ui> and at who signed in over SSH.
        </li>
        <li>
          Look at <Ui>Security overview</Ui>.
        </li>
        <li>
          Restore a database beside the present one. Then you know the way before you need it. Download a backup every
          week, not only now.
        </li>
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
          1 year, unless you choose otherwise, and never more than 100,000 entries. It is part of the state of the
          console, <code>/var/lib/redgres/redgres.db</code>.
        </Term>
        <Term name="Backups">
          All of the last two days, and of the days before one for each of the last 7 that have one, unless you choose
          otherwise. They lie in <code>/var/lib/redgres/backups</code>.
        </Term>
        <Term name="Logs of the containers">
          At most 30 MB each for Redis, pgAdmin and Redis Insight. Docker keeps them in{" "}
          <code>/var/lib/docker/containers</code>.
        </Term>
      </Terms>
      <H2>Change a limit</H2>
      <Terms>
        <Term name="Server logs and audit log">
          Go to <Ui>Settings</Ui>, <Ui>Logs and records</Ui>, and choose. More is saved at once. Less deletes the oldest
          records for good, so it asks for your Redgres password.
        </Term>
        <Term name="Backups">
          Delete single ones on the page <Ui>Backup and restore</Ui>. To keep fewer in general, choose <Ui>Change</Ui>{" "}
          under <Ui>Automatic backups</Ui> there. The next backup deletes the older ones.
        </Term>
        <Term name="Containers">Their limit is fixed. When a log is full, the oldest part of it goes.</Term>
      </Terms>
      <H2>How the server logs are shortened</H2>
      <p>
        A job looks at them every hour, and right after you change the limit. Half of the limit is for the journal of
        the system, 32 MB of it for what Redgres itself writes, a quarter for PostgreSQL and PgBouncer, and a quarter
        for the files{" "}
        <On system="debian">
          <code>syslog</code>, <code>auth.log</code> and <code>kern.log</code>
        </On>
        <On system="rhel">
          <code>messages</code>, <code>secure</code>, <code>cron</code> and <code>maillog</code>
        </On>
        . The system writes these files only if <code>rsyslog</code> is installed. When one of the three is over its
        share, its oldest lines go, also while the others have room.
      </p>
      <p>
        Between two runs the logs can grow past the limit. If they do that every day, find out who writes so much:{" "}
        <DocLink to="logs" />.
      </p>
      <H2>If the disk is full</H2>
      <p>PostgreSQL stops, and Redis can no longer save. Nothing is lost yet, if you make room the right way.</p>
      <ol>
        <li>Look how full the disk is, and what takes the space.</li>
        <li>
          Clean up under <Ui>Updates and clean-up</Ui>, and shorten the logs. Both are safe. If the console does not
          answer any more, the commands below do it.
        </li>
        <li>
          If the backups are the largest part, download the newest one, then delete older ones and keep fewer days:{" "}
          <DocLink to="backups" at="How long they stay">
            How long they stay
          </DocLink>
          .
        </li>
        <li>If the databases are the largest part, get a bigger disk from your hosting company.</li>
        <li>When there is room again, start PostgreSQL if it stopped.</li>
      </ol>
      <p>
        Never delete files below <DatabaseFiles />, whatever their names say. <code>pg_wal</code> is not a log to read:
        without it the databases do not start.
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
        pgAdmin and Redis Insight are complete tools for PostgreSQL and Redis. Use them for what this console leaves
        out: your own SQL, the structure of tables, or special types of Redis values.
      </Lead>
      <H2>Open a tool</H2>
      <ol>
        <li>Connect a domain first. Without one the page of the tool says that it has no address yet.</li>
        <li>
          Go to <Ui>pgAdmin</Ui>, below PostgreSQL, or to <Ui>Redis Insight</Ui>, below Redis, and choose{" "}
          <Ui>Open pgAdmin</Ui> or <Ui>Open Redis Insight</Ui>. A new tab opens.
        </li>
        <li>If Cloudflare asks for your e-mail address, sign in as you do for the console.</li>
      </ol>
      <p>The link works once and for one minute, so a bookmark does not help. Always go through the console.</p>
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
        <code>\c DATABASE</code> goes to a database, <code>\dt</code> lists its tables, <code>\q</code> leaves. pgAdmin
        on your own computer works too, once you{" "}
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
      <p>
        Redis Insight asks for no password and keeps the ones you save in it. So only this console can open it: it has
        no port, and other programs, websites and containers on your server cannot reach it.
      </p>
      <H2>The login of pgAdmin</H2>
      <p>
        You need it rarely, because the console signs you in. <Ui>Reveal login</Ui> on the page <Ui>pgAdmin</Ui> shows
        the e-mail address, the password and the master password. The master password protects what you save in pgAdmin.
      </p>
      <H2>If a tool does not open</H2>
      <Terms>
        <Term name="Nothing happens">
          The browser blocked the new tab. Allow pop-ups for this site, then try again.
        </Term>
        <Term name="“Open this tool from the Redgres console.”">
          The sign-in of the tool is over, or you used its address directly. Open it from its page in the console.
        </Term>
        <Term name="An error page of Cloudflare">
          Look at the tunnel and at the container. The log says why a tool stopped. The last two commands restart it.
        </Term>
      </Terms>
      <Cmd id="services-containers" />
      <Cmd id="logs-pgadmin" />
      <Cmd id="logs-redisinsight" />
      <Cmd id="pgadmin-restart" />
      <Cmd id="redisinsight-restart" />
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
