import { Cmd, DocLink, Example, H2, Lead, On, Term, Terms, Ui } from "../articleParts";

const recoveryGuide = "https://github.com/SSujitX/redgres/blob/master/docs/BACKUP_RECOVERY.md";
const timescaleGuide = "https://www.tigerdata.com/docs/self-hosted/latest/backup-and-restore/logical-backup";

export function Backups() {
  return (
    <>
      <Lead>
        Every day, or on the days that you choose, Redgres saves all databases, Redis and its own records on this
        server, and proves that they can be restored. One thing is left for you: say where a copy goes that does not lie
        on this server.
      </Lead>
      <H2>What happens at a backup</H2>
      <ol>
        <li>
          It begins by itself at 02:30 in the time zone of the server, unless you chose another time. Your applications
          go on.
        </li>
        <li>Every database is saved, then Redis and the records of the console.</li>
        <li>
          The backup is restored into a closed copy, and the rows are counted. This is the restore test. With several
          backups a day it runs once.
        </li>
        <li>Backups that are old enough are deleted.</li>
      </ol>
      <p>
        If the server was off at that time, the backup begins within half an hour after the next start. A database that
        cannot be saved does not stop the others, and the page <Ui>Backup and restore</Ui> names it. The same goes for
        Redis: when it does not run, your databases are saved all the same, and the backup says that it is without
        Redis. This belongs to the full installation; an installation of the application alone has no backups.
      </p>
      <H2>Choose the days and the time</H2>
      <p>
        On the page <Ui>Backup and restore</Ui>, <Ui>Automatic backups</Ui> says when the next one comes. Choose{" "}
        <Ui>Change</Ui> there for other days, another time, or how many days are kept. The time is the one of the
        server, and the window says what that is for you. What you choose counts from the moment you save it.
      </p>
      <p>
        On each of these days there can be more than one: every 12, 6, 4, 3 or 2 hours, or every hour, counted from the
        time that you chose. So less work is lost when you have to go back. All backups of two days stay then, and that
        takes room: with one every hour these are 48.
      </p>
      <p>
        <Ui>Off</Ui> ends the automatic backups. <Ui>Turn on</Ui> begins them again on the same days. While they are
        off:
      </p>
      <ul>
        <li>
          <Ui>Back up now</Ui> works as before.
        </li>
        <li>The backups that are there stay. Old ones are deleted only when a new one is made.</li>
        <li>
          A database can still be deleted only with a backup from the last 24 hours. So make one first. The same holds
          when you chose fewer days.
        </li>
        <li>There is no warning when the last backup gets old.</li>
      </ul>
      <p>
        <Ui>Stopped on the server</Ui> means that somebody turned the timer off there. The console cannot turn it on
        again, so it shows the command.
      </p>
      <H2>What is in a backup, and what is not</H2>
      <Terms>
        <Term name="In it">
          All databases with their users and passwords, Redis with its users, and your account and the audit list of the
          console.
        </Term>
        <Term name="Only in a download">
          The key that opens the saved passwords. So the file alone is enough for a new server.
        </Term>
        <Term name="Not in a download">
          Databases that somebody made without Redgres. The backup on this server has them, and the page names them
          before you download. One command{" "}
          <DocLink to="postgres-databases" at="A database that was made by hand">
            hands them over
          </DocLink>
          , and the next backup has them for a download too.
        </Term>
        <Term name="In neither">
          Files that your applications keep on this server, the domain with its certificates, and the settings below{" "}
          <code>/etc/redgres</code>.
        </Term>
      </Terms>
      <H2>Make one now</H2>
      <p>
        Choose <Ui>Back up now</Ui> before an update, or before you change a database by hand. You can close the page
        meanwhile. The next one can begin ten minutes after it ended, or later when it took longer than that.
      </p>
      <p>In a shell there is no such pause:</p>
      <Cmd id="backup-run" />
      <Cmd id="backup-stop" />
      <H2>How long they stay</H2>
      <p>
        Every backup of the last two days stays. Of the days before, one stays for each of the last 7 days that have
        one: the newest that was made by itself, or one of yours when there is no other. So backups by hand push out
        neither the days before nor the one of the night, and nothing goes while no new ones are made. The newest that
        passed its test and the last good one of every database and of Redis are kept as well, however old they are.
        That of a deleted database stays for 30 days.
      </p>
      <p>
        When the disk has no room for the next one, the oldest of the last two days go first, never the last good one.
        An automatic backup does that by itself. Before <Ui>Back up now</Ui> deletes one, the page shows you which, and
        asks.
      </p>
      <p>
        Choose another number under <Ui>Automatic backups</Ui>, from 3 to 365. Only days with a backup count, so with
        one backup a week, 7 days are 7 weeks. If you choose fewer than before, the next backup deletes the older ones.
      </p>
      <p>
        Until you save a choice there, the number is <code>REDGRES_BACKUP_KEEP</code> in the settings file. After that
        this setting does nothing. See{" "}
        <DocLink to="files-settings" at="Settings you may change">
          Settings you may change
        </DocLink>
        .
      </p>
      <Cmd id="backup-size" />
      <H2>Take one to another computer</H2>
      <p>
        The backups lie on the same disk as the databases. If the server is lost, they are lost with it. So download one
        every week, and after every large change, or let Redgres{" "}
        <DocLink to="backups" at="Send each one away by itself">
          send each one away by itself
        </DocLink>
        .
      </p>
      <ol>
        <li>
          Open <Ui>Backup and restore</Ui> and choose <Ui>Download</Ui> on one whose restore test passed.
        </li>
        <li>
          Choose a password for the file and let your password manager save it. Redgres does not keep it, and without it
          nobody can open the file.
        </li>
        <li>
          Enter your Redgres password as well and choose <Ui>Download</Ui>. The page says when the file was sent
          completely.
        </li>
        <li>
          Choose <Ui>Upload a backup</Ui> and open it once. Now you know that the file and its password are right.
        </li>
      </ol>
      <p>
        With this file you can <DocLink to="move-server">move to another server</DocLink>, also after this one is lost.
        And it can be <DocLink to="open-backup-file">opened without Redgres</DocLink>.
      </p>
      <H2>Send each one away by itself</H2>
      <p>
        After each automatic backup Redgres can send the same locked file as a download to another place: a storage with
        S3, as many providers have it, or a server with SFTP. Nobody there can read it.
      </p>
      <ol>
        <li>
          At your provider make a bucket for the copies, and a key that may read, write, list and delete in this bucket
          only. For SFTP make a user of its own.
        </li>
        <li>
          On the page <Ui>Backup and restore</Ui>, under <Ui>Copies away from this server</Ui>, choose <Ui>Set up</Ui>{" "}
          and type what your provider shows. <Ui>Test</Ui> writes a small file there, reads it and deletes it, and says
          in words what is wrong. For SFTP it first shows the key of the other server, which begins with SHA256. On a
          server of your own, this command shows the same key:
          <Example title="On the other server">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</Example>
        </li>
        <li>
          Choose a password for the copies and let your password manager save it. Without it nobody can open a copy, not
          even you.
        </li>
        <li>
          Choose how long the copies stay there, and <Ui>Turn on</Ui>. The newest backup goes at once.
        </li>
      </ol>
      <p>
        The page then says when the last copy arrived and how large it was. A copy that does not work is tried again
        after five minutes, half an hour and two hours, and the backup on this server is good all the same.{" "}
        <Ui>Overview</Ui> says so when nothing has left the server for a week. Databases that somebody made without
        Redgres are not in the copies, and the page names them.
      </p>
      <Terms>
        <Term name="How long they stay">
          Of the last two days every copy, and before that the newest of each day, for as many days as you choose. Days
          without a copy do not count, so after a break the old ones are still there. The last complete copy and the
          last one whose restore test passed always stay. Redgres deletes only copies of this server, so several servers
          can use one bucket.
        </Term>
        <Term name="Safe from somebody who breaks in">
          Choose <Ui>Always, delete nothing</Ui>, a key that may not delete, and a storage that keeps old versions,
          because such a key can still overwrite a file. Then the copies cannot be destroyed from this server. Let a
          rule of your storage delete the old ones.
        </Term>
        <Term name="Where the key and the password are">
          In a file on this server that only root can read. The console cannot show them again, and they are in no
          backup. A new server does not know the place until you type it there.
        </Term>
        <Term name="A place in your own network">
          Redgres sends nothing to an address inside this server or its network, until root allows it with a line in a
          file, such as <code>192.168.1.20</code> or <code>10.0.0.0/8</code>:
        </Term>
      </Terms>
      <Cmd id="backup-copies-allow" />
      <p>
        If you changed your Redgres password while the helper for the copies did not run, it still asks for the old one.
        This gives it the new one:
      </p>
      <Cmd id="backup-copies-password" />
      <H2>Bring a copy back</H2>
      <p>
        A copy is the same file as a download. Load it from your provider in the browser and choose{" "}
        <Ui>Upload a backup</Ui>, or bring it to the server with these commands. The first one names the copies that are
        there. If your key may not list them, take the name from your provider and type it behind the second command.
      </p>
      <Cmd id="backup-copies" />
      <Cmd id="backup-fetch" />
      <p>
        On a new server the second command asks for the place and its key first. Then{" "}
        <DocLink to="move-server" at="3. Restore it on the new server">
          restore everything from the file
        </DocLink>
        .
      </p>
      <p>To write the same locked file to a disk of this server or into a program of yours:</p>
      <Cmd id="backup-export" />
      <H2>With a command of your own</H2>
      <p>
        Redgres can also run a command of yours after each backup and give it the folder of the backup. The example uses
        restic, which encrypts everything before it leaves.
      </p>
      <p>
        This is the backup as it lies here, without the key for the saved passwords, and the first page of a new server
        does not take it. So keep a downloaded file as well.
      </p>
      <Cmd id="backup-offhost-restic" />
      <Cmd id="backup-offhost-prepare" />
      <p>
        Put one line into each file. The first says where the copy goes, the second is a long password you make up. Keep
        that password away from this server too: without it nobody can read the copy.
      </p>
      <On system="debian">
        <p>
          <code>editor</code> opens nano, unless you chose another editor. In nano,{" "}
          <span className="keys">
            <kbd>Ctrl</kbd> <kbd>O</kbd>
          </span>{" "}
          and <kbd>Enter</kbd> save, and{" "}
          <span className="keys">
            <kbd>Ctrl</kbd> <kbd>X</kbd>
          </span>{" "}
          leaves.
        </p>
        <Example title="Edit both files">
          {"editor /etc/redgres-offhost/repository\neditor /etc/redgres-offhost/password"}
        </Example>
      </On>
      <On system="rhel">
        <p>
          This opens the editor vi. Press <kbd>i</kbd> to write. To save, press <kbd>Esc</kbd>, type <code>:wq</code>{" "}
          and press <kbd>Enter</kbd>.
        </p>
        <Example title="Edit both files">
          {"vi /etc/redgres-offhost/repository\nvi /etc/redgres-offhost/password"}
        </Example>
      </On>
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
        Now make a backup in the shell. <Ui>Copy outside this server</Ui> must then say <Ui>By your own command</Ui>.
        The command must send the backup over the network, because it runs without access to other disks. Redgres never
        deletes old copies on the other server.
      </p>
      <H2>If something is wrong</H2>
      <p>
        <Ui>Backup and restore</Ui> and <Ui>Overview</Ui> say so in words, also when an automatic backup is late. The
        older backups stay whole. In a shell you see codes:
      </p>
      <Cmd id="backup-status" />
      <Cmd id="logs-backup" />
      <Terms>
        <Term name={<code>disk_full</code>}>
          There is not enough room for the backup. Make room, or keep fewer days. When the room goes while it is made,
          it stops in time, and what did fit is a backup that names the rest. When only its test does not fit, which
          needs about twice the largest database, the backup is made and says that nobody tested it.
        </Term>
        <Term name={<code>postgres_unavailable</code>}>PostgreSQL did not answer. Start it, then make a backup.</Term>
        <Term name={<code>postgres_backup_failed</code>}>
          A database could not be saved. The others are. The log names it, with the step.
        </Term>
        <Term
          name={
            <>
              <code>redis_unavailable</code>, <code>redis_backup_failed</code>
            </>
          }
        >
          Redis did not answer, or ended while it was saved. All databases are saved, and this backup is without Redis.
          Start it, then make another one.
        </Term>
        <Term name={<code>sqlite_backup_failed</code>}>
          The records of Redgres could not be read: your account and the audit list. The databases and Redis are saved.
        </Term>
        <Term name={<code>restore_test_failed</code>}>
          The backup was made, but a part of it could not be restored. Do not rely on that part. The log names it.
        </Term>
        <Term name={<code>off_host_failed</code>}>
          The backup is good, but the command of your own did not copy it. Look at that command and at the other server.
        </Term>
        <Term name={<code>storage_failed</code>}>
          The folder of the backups has the wrong owner or rights. It must belong to <code>redgres</code>.
        </Term>
        <Term name={<code>retention_failed</code>}>
          The backup is good, but old ones could not be deleted. Watch the disk.
        </Term>
        <Term name={<code>not_supported</code>}>
          PostgreSQL or Redis is not on this server, or the port in the settings is not the one of the installed
          cluster.
        </Term>
        <Term
          name={
            <>
              <code>cancelled</code>, <code>timed_out</code>, <code>interrupted</code>
            </>
          }
        >
          The backup was stopped, took too long, or the server went down. Make another one. An automatic one that a
          restart of the server cut off is made again by itself.
        </Term>
      </Terms>
      <H2>What a backup cannot do</H2>
      <ul>
        <li>
          It brings back the time when it was made, not any minute. With one a day, up to a day of work can be missing,
          and more if you chose fewer days.
        </li>
        <li>The backups on this server are not locked. Whoever becomes root here has all your data.</li>
        <li>The restore test proves that the files are good, not that your application works with them.</li>
        <li>A complete removal of Redgres deletes the backups on this server as well. Download one first.</li>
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
        The page Backup and restore brings a database back. What you have now is never deleted on the way, so you can
        always go back.
      </Lead>
      <H2>Choose where it goes</H2>
      <ol>
        <li>
          Open <Ui>Backup and restore</Ui> and choose <Ui>Restore</Ui> on a backup that still has what you need.
        </li>
        <li>Choose the database, then one of two ways:</li>
      </ol>
      <Terms>
        <Term name="Beside the present database">
          Makes a copy, for example <code>shop_from_20261225</code>. Your application does not notice it. Take this way
          to look first, or when only some rows are missing.
        </Term>
        <Term name="In place of the present database">
          Your application gets the state of the backup and is away for some seconds. What was written since then is
          only in the present database, which is kept, for example as <code>shop_before_20261225</code>. Take this way
          when the whole database is damaged.
        </Term>
      </Terms>
      <p>
        Then enter your Redgres password. The page shows each step, and you can close it meanwhile. The user and the
        password of the database stay the same. A copy can take the place later: choose <Ui>Put it in place</Ui> under{" "}
        <Ui>Kept from a restore</Ui>.
      </p>
      <H2>Take back only some rows</H2>
      <p>
        Rows were deleted by mistake, and what was written since then must stay. Restore the database beside the present
        one. Then take back what is missing from the copy.
      </p>
      <p>
        If it is a handful of rows, open the copy and the database on the page <Ui>Databases</Ui>, each in a tab of your
        browser, and type the rows in with <Ui>Add row</Ui>. Values that were changed by mistake go back the same way.
        Changes of rows have to be{" "}
        <DocLink to="postgres-rows" at="Allow changes first">
          allowed first
        </DocLink>
        .
      </p>
      <p>
        If there are many, these commands add every row of the copy whose key the database does not have. What is there
        stays as it is. The password they ask for is behind <Ui>Reveal</Ui> on the database.
      </p>
      <Cmd id="rows-name" />
      <Cmd id="rows-count" />
      <Cmd id="rows-take-back" />
      <ul>
        <li>The table needs a primary key. Without one, every row comes in once more, also those that are there.</li>
        <li>
          Begin with the table that others point to, for example customers before orders. In the wrong order it says{" "}
          <code>violates foreign key constraint</code> and changes nothing.
        </li>
        <li>Rows that somebody deleted on purpose since the backup come back too.</li>
        <li>Triggers of the table run for each row that comes in, as for a new one.</li>
      </ul>
      <p>
        Then count again. If the number of the database did not grow, no row came back. Look at your application as
        well. At the end type <code>unset PGPASSWORD</code>, and delete the copy on the page <Ui>Backup and restore</Ui>
        .
      </p>
      <H2>Undo a restore</H2>
      <p>
        The database from before stands under <Ui>Kept from a restore</Ui>. Choose <Ui>Undo</Ui>, and the two change
        places again. What was written after the restore is then in the one that is kept.
      </p>
      <p>
        A kept database takes room, and no backup has it. Delete it when your application has worked well for some days.
        Three can be kept for one database, and three for Redis. Then the next restore is refused until you delete one.
      </p>
      <H2>A database that was deleted</H2>
      <p>
        It stands under <Ui>Deleted databases</Ui> for 30 days. Choose <Ui>Bring it back</Ui>. It gets its old name,
        user and password, and your application goes on as before. If the old password cannot come back, there is a new
        one, and the page says so. One with{" "}
        <DocLink to="restore-by-hand" at="A database with TimescaleDB">
          hypertables of TimescaleDB
        </DocLink>{" "}
        comes back only by hand.
      </p>
      <H2>Redis</H2>
      <p>
        Choose <Ui>Restore</Ui> on a backup, then <Ui>Redis, all keys</Ui>. All keys of all projects go back to the time
        of the backup, and Redis is away for some seconds. Users and passwords stay as they are. The present keys are
        kept, so <Ui>Undo</Ui> works here too.
      </p>
      <H2>From a file that you downloaded</H2>
      <p>
        Choose <Ui>Upload a backup</Ui> and enter its password. The backup then stands in the list for a week, and you
        can restore from it like from the others. This also works with a file from another server.
      </p>
      <H2>What does not come back</H2>
      <p>
        A restore gives nothing from a backup special rights, because code in it could misuse them. The page names what
        it therefore left out, and why. Look whether your application needs it.
      </p>
      <p>
        The extensions that the page <Ui>Extensions</Ui> lists come back by themselves. When some are not installed
        here, the restore names all of them and changes nothing. Install them on that page, then restore again.
      </p>
      <Terms>
        <Term name="It needs an administrator of PostgreSQL">
          Event triggers, subscriptions, functions in C, some settings, and rows that somebody added to a table of an
          extension. The commands below add them.
        </Term>
        <Term name="PostgreSQL 19 does not have it any more">
          The settings <code>standard_conforming_strings</code> and <code>escape_string_warning</code>. No command
          brings them back. Look whether your application writes a backslash into its SQL: in quotes it is always a
          plain character now.
        </Term>
        <Term name="It is about another user">
          Rights, rules for rows, and memberships of a user who was deleted, who is on another server, or who does not
          belong to the project. If you still need that user, make it first. Then the commands below add the rights. A
          membership goes with <code>GRANT</code>.
        </Term>
        <Term name="It is too long for Redgres to copy">
          The comment of a database is copied up to 8 KB, its default rights up to 1 MB. The database from before still
          has them.
        </Term>
        <Term name="A Redis user with other rules">
          Redgres brings back only rules that it gives itself. Make the user again on <Ui>ACL users</Ui>.
        </Term>
        <Term name="A user who cannot belong to a project">
          A user with this name is here already and may do more than a project, or the name belongs to the system. The
          databases of this user do not come back either.
        </Term>
      </Terms>
      <p>
        These commands show what the backup has, and add it with every right. So read it first. Run them in one shell.
      </p>
      <Cmd id="restore-choose" />
      <p>
        That is the newest backup of this server. One from a file that you opened on the page has a folder in{" "}
        <code>/var/lib/redgres/opened</code>. For that one type <code>SET=/var/lib/redgres/opened/NAME</code>, and read
        in its <code>README.txt</code> which file is which database.
      </p>
      <Cmd id="restore-contents" />
      <Cmd id="restore-name" />
      <Cmd id="restore-part-find" />
      <Cmd id="restore-part-show" />
      <Cmd id="restore-part-add" />
      <p>A setting, a comment, or a right on the database itself is not in that list. This shows them:</p>
      <Cmd id="restore-part-own" />
      <H2>If a kept database cannot be deleted</H2>
      <p>Redgres ends the connections to it. Three things can stay in the way, and the page says which one it is:</p>
      <Terms>
        <Term name="A subscription">
          The database gets data from another server. The command below ends that, and the other server stops keeping
          data for it.
        </Term>
        <Term name="A program that copies its changes">
          Another server or a tool reads each change of this database. Stop it there.
        </Term>
        <Term name="A transaction that waits for its second half">
          Open psql as administrator, go to the kept database with <code>\c</code>, find the transaction in{" "}
          <code>pg_prepared_xacts</code>, and end it with <code>ROLLBACK PREPARED</code>.
        </Term>
      </Terms>
      <Cmd id="restore-subscription-drop" />
      <p>Then delete the kept database again on the page.</p>
      <H2>If your application waits after a restore</H2>
      <p>
        While a database is exchanged, PgBouncer lets the applications on port 6432 wait for some seconds. If it does
        not answer after that, they go on waiting, although the page says that the database is back. Redgres tries it
        again every minute. Until then no other restore begins, and the page says that the server did not begin.
      </p>
      <p>
        Restart PgBouncer in a shell. The page <Ui>Updates and clean-up</Ui> cannot do it, because it waits for the
        restore. Your data is not touched.
      </p>
      <Cmd id="pgbouncer-restart" />
      <H2>What the page may say</H2>
      <Terms>
        <Term name="Not enough room">
          A restore needs room for the whole database a second time. <DocLink to="disk-space" /> shows how to make room.
        </Term>
        <Term name="PostgreSQL has to be updated first">
          Older versions have a fault that a bad backup could use. The update is on the page{" "}
          <Ui>Updates and clean-up</Ui>.
        </Term>
        <Term name="It comes from a newer PostgreSQL or Redis">
          An older version cannot read what a newer one wrote, and an update of this server does not change that. Such a
          backup comes back on a new server. <DocLink to="move-server" /> shows how.
        </Term>
        <Term name="It has an old setting that PostgreSQL 19 does not have">
          This is about how a database reads a backslash.{" "}
          <DocLink to="move-server" at="If a database has the old strings">
            What to do then
          </DocLink>
          .
        </Term>
        <Term name="Its test failed">Choose another backup. One of a day before is often good.</Term>
        <Term name="PostgreSQL did not accept something">
          The files are whole, but rows in them break a rule of their own table, for example. Choose another backup. The
          log has the reason.
        </Term>
        <Term name="It has hypertables of TimescaleDB">
          Redgres cannot restore these, also not on another server, and changes nothing. They are in the backup, and{" "}
          <DocLink to="restore-by-hand" at="A database with TimescaleDB">
            you can bring them back by hand
          </DocLink>
          . Try that before you delete such a database.
        </Term>
        <Term name="The keys need more memory">
          Redis refuses everything above its limit.{" "}
          <DocLink to="redis-keys" at="If Redis is full">
            If Redis is full
          </DocLink>{" "}
          shows how to raise it. The present keys are in use again meanwhile.
        </Term>
      </Terms>
      <p>
        If the console itself does not run, see <DocLink to="restore-by-hand" />.
      </p>
    </>
  );
}

export function MoveServer() {
  return (
    <>
      <Lead>
        One downloaded file brings everything to a new server. The old one stays as it is, so you can go back until the
        last step.
      </Lead>
      <H2>What comes along</H2>
      <Terms>
        <Term name="Comes along">
          The databases with their users and passwords, Redis with its keys and users, your account and the audit list.
        </Term>
        <Term name="Stays behind">
          The domain, API keys, what you chose in Settings and under <Ui>Automatic backups</Ui>, the place for copies
          away from the server, databases that were made without Redgres, and files that your applications keep on the
          old server. Copy those files and databases yourself. The restore names the databases.
        </Term>
        <Term name="Comes only by hand">
          A database with hypertables of TimescaleDB. It is in the file, but the restore leaves it out and says so. Read{" "}
          <DocLink to="restore-by-hand" at="A database with TimescaleDB">
            how to bring it back
          </DocLink>{" "}
          before you move.
        </Term>
      </Terms>
      <H2>1. Stop your applications</H2>
      <p>What they write from now on would stay on the old server.</p>
      <H2>2. Download a backup</H2>
      <p>
        On the old server open <Ui>Backup and restore</Ui> and choose <Ui>Back up now</Ui>. When its restore test is
        done, choose <Ui>Download</Ui>. You need the password of the file on the new server.
      </p>
      <H2>3. Restore it on the new server</H2>
      <p>
        Install Redgres with the same version of PostgreSQL or a newer one. If a database uses an extension that does
        not come with PostgreSQL, such as TimescaleDB, choose the version of the old server: not every extension is
        ready for the newest one. The new server must be empty.
      </p>
      <Cmd id="install" />
      <ol>
        <li>
          Open the link that the installation prints, and choose <Ui>Restore from a backup file</Ui>.
        </li>
        <li>
          Choose the file. Keep the page open until it has arrived. After a break it goes on where it stopped, with the
          same file: a backup that you download again is another one and starts from the beginning.
        </li>
        <li>
          Go back to the window where you installed. If it still waits for your account, press{" "}
          <span className="keys">
            <kbd>Ctrl</kbd> <kbd>C</kbd>
          </span>{" "}
          there first. Run the command below and type the password of the file. It shows what is in the file and asks
          before it begins.
        </li>
        <li>
          It also asks for the password of your old account. With it the account comes along. Without it you get a link
          to make a new one.
        </li>
      </ol>
      <Cmd id="restore-everything" />
      <p>You can close that window while it works. The same command shows it again.</p>
      <p>
        A large file is faster over SSH. SERVER is the address of the new server. Put the name of the file behind the
        command there:
      </p>
      <Example title="On your own computer">scp redgres-db1-2026-12-25.age root@SERVER:/root/</Example>
      <Example title="On the new server">/opt/redgres/current/redgres restore /root/redgres-db1-2026-12-25.age</Example>
      <p>
        If the old server sent its copies to a storage or to another server, the new one can load the file from there.
        It asks for the place, shows what is there, and names the command that restores it:
      </p>
      <Cmd id="backup-fetch" />
      <H2>4. Look at the new server</H2>
      <p>
        Sign in with the name and password of the old server. <Ui>Overview</Ui> says what came back and what is left to
        do. If a database did not come back, it says why. If it can still come, the opened file stays on the server for
        a day, and a command on that page adds the database later.
      </p>
      <p>
        If your account did not come along, the window on the server and the page where you sent the file say so, and
        how to sign in then.
      </p>
      <p>
        Until here nothing is decided. If you do not like what you see, start your applications on the old server again.
      </p>
      <H2>5. Move the domain</H2>
      <ol>
        <li>
          On the old server open <Ui>Domain &amp; Network</Ui> and choose <Ui>Disconnect domain</Ui>.
        </li>
        <li>
          On the new server connect it, with the same names: <DocLink to="connect-domain" />.
        </li>
        <li>
          <DocLink to="postgres-connect" at="Open access to other computers">
            Open access to other computers
          </DocLink>{" "}
          if applications run there. One that uses the IP address of the old server needs the new one.
        </li>
        <li>Start your applications. Make new API keys if you used some.</li>
        <li>
          Set up the <DocLink to="alerts">alerts</DocLink> again, so that the new server writes to you when something is
          wrong.
        </li>
        <li>
          If you had chosen other days or another time for the backups, choose them again. Until then the new server
          makes one every day at 02:30.
        </li>
        <li>
          If copies went away from the old server, set them up again on the page <Ui>Backup and restore</Ui>, under{" "}
          <Ui>Copies away from this server</Ui>. Until then none leaves the new server.
        </li>
        <li>
          If the old server asked for a code at sign-in, turn that on again in <Ui>Settings</Ui>, under{" "}
          <Ui>Your sign-in</Ui>.
        </li>
        <li>Change your password if you signed in at an address with port 8989. There it was not encrypted.</li>
        <li>Turn the old server off after some days. First copy what the restore named as only on the old server.</li>
      </ol>
      <H2>If the old server is lost</H2>
      <p>
        Begin with step 3 and the last file that you downloaded, or the last copy at the other place. What was written
        after it is gone.
      </p>
      <p>
        When you connect the domain, Redgres replaces what the old server left at Cloudflare. If it says that another
        server is still connected to this domain, the old one still runs somewhere. Turn it off first.
      </p>
      <H2>If the file is refused</H2>
      <p>
        Sometimes the file needs an empty server with another PostgreSQL. If nobody uses the new server yet, delete
        everything there as{" "}
        <DocLink to="updates" at="Remove Redgres">
          Remove Redgres
        </DocLink>{" "}
        says, and install that version. If somebody uses it, take another server, because all databases on it would be
        lost.
      </p>
      <Terms>
        <Term name="This server is in use">
          Everything can be restored only on an empty server. On one that you use already, open the file under{" "}
          <Ui>Backup and restore</Ui> and restore single databases.
        </Term>
        <Term name="The file comes from a newer version">
          Of Redgres: update the new server, then run the command again. Of PostgreSQL: the new server needs that
          version too.
        </Term>
        <Term name="A database needs an extension">
          The screen names every one that is missing, and shows one command that installs them. When the console runs
          already, its page <Ui>Extensions</Ui> can install them too. Then restore again. If neither knows one, look for
          the package yourself:{" "}
          <DocLink to="restore-by-hand" at="Restore one database">
            Find the package of an extension
          </DocLink>
          . If there is none for this PostgreSQL, the database needs a server with the version of the old one. The other
          databases do not wait for it.
        </Term>
      </Terms>
      <H2>If a database has the old strings</H2>
      <p>
        In old databases a backslash in quotes can have a special meaning. The setting{" "}
        <code>standard_conforming_strings</code> is off there, and PostgreSQL 19 does not have that any more. Redgres
        does not change it by itself, because functions in the database could then give other results.
      </p>
      <ol>
        <li>Turn it on, on the old server. PgBouncer keeps the old value until it is restarted:</li>
      </ol>
      <Cmd id="strings-on" />
      <Cmd id="pgbouncer-restart" />
      <p>If you installed Redgres without PgBouncer, leave its restart out, and use port 5432 in the next step.</p>
      <ol start={2}>
        <li>Look at it the way your application connects. It has to say on:</li>
      </ol>
      <Example title="With the user of your application, asks for its password">
        {`psql "host=127.0.0.1 port=6432 dbname='DATABASE' user=PROJECT_USER sslmode=require" -c "SHOW standard_conforming_strings"`}
      </Example>
      <p>If it still says off, the user has this setting too. Take it away, then restart PgBouncer once more:</p>
      <Cmd id="strings-user" />
      <ol start={3}>
        <li>
          Restart your application and look whether it still works. To go back, use the first command with off, and
          restart PgBouncer.
        </li>
        <li>Stop your application again. What it writes from now on would stay on the old server.</li>
        <li>
          Choose <Ui>Back up now</Ui> there, download the new backup and restore it. If the other databases are on the
          new server already, upload the file there under <Ui>Backup and restore</Ui> and restore only this one.
        </li>
      </ol>
      <p>
        If the old server is gone, restore the file on an empty server with PostgreSQL 18. There everything comes back
        as it was, and you can stay with it. Follow these steps on it only if the database has to move to 19 one day.
      </p>
    </>
  );
}

export function OpenBackupFile() {
  return (
    <>
      <Lead>
        A downloaded backup does not need Redgres. The free program age unlocks it with its password, and tar unpacks
        it. Try this once with a file of yours, before you need it.
      </Lead>
      <H2>Unlock it</H2>
      <Cmd id="backup-file-age" />
      <Cmd id="backup-file-open" />
      <p>
        Any other computer can do it too. Install the program, then open the file in two steps. Take the second one only
        when the first ended without an error. Otherwise the file is not complete.
      </p>
      <Terms>
        <Term name="macOS">
          <code>brew install age</code>
        </Term>
        <Term name="Windows">
          <code>winget install --id FiloSottile.age</code>, then open a new window of PowerShell.
        </Term>
      </Terms>
      <Example title="On macOS or Windows">
        {"age -d -o backup.tar redgres-db1-2026-12-25.age\ntar -xf backup.tar"}
      </Example>
      <H2>What is in it</H2>
      <Terms>
        <Term name={<code>README.txt</code>}>Says which file is which database, and what to do with it.</Term>
        <Term name={<code>postgres-0003.dump</code>}>
          A database, one file for each. <code>pg_restore</code> reads it.
        </Term>
        <Term
          name={
            <>
              <code>redis.rdb</code>, <code>redis-users.acl</code>
            </>
          }
        >
          The keys of Redis, and its users.
        </Term>
        <Term name={<code>redgres.sqlite</code>}>The records of the console. SQLite reads them.</Term>
        <Term name={<code>inventory.json</code>}>
          The databases, users, settings and rights. The saved passwords in it are encrypted.
        </Term>
        <Term name={<code>vault-key</code>}>The key for these passwords.</Term>
      </Terms>
      <H2>Put a database into another PostgreSQL</H2>
      <p>Make a new, empty database there with a user of its own. Then this puts the tables and the data into it:</p>
      <Cmd id="backup-file-database" />
      <ul>
        <li>
          The program must be at least as new as the PostgreSQL of the backup.{" "}
          <On system="debian">
            It is in the package <code>postgresql-client-19</code> of the PostgreSQL project.
          </On>
          <On system="rhel">
            It is in the package <code>postgresql19</code> of the PostgreSQL project.
          </On>
        </li>
        <li>
          Never do this as the administrator of that PostgreSQL. A database can hold code that runs while it is
          restored, and a user of its own keeps that code away from everything else.
        </li>
        <li>An extension that is missing there is named as an error. The rest comes in all the same.</li>
      </ul>
      <H2>Look at the keys of Redis</H2>
      <p>This starts a second Redis with the saved keys, away from the one you use:</p>
      <Cmd id="backup-file-redis" />
      <H2>When you are done</H2>
      <Cmd id="backup-file-delete" />
    </>
  );
}

export function RestoreByHand() {
  return (
    <>
      <Lead>
        For the day the console does not run. These commands bring back one database, Redis or the records of the
        console. Do it over SSH, in one shell from the first to the last command.
      </Lead>
      <p>
        As long as the console runs, use the page Backup and restore. It is safer, because it gives a backup no rights:{" "}
        <DocLink to="restore" />. If the page says that a backup holds something that a project cannot have, or needs an
        extension that the page Extensions does not list, these commands bring the database back.
      </p>
      <H2>Before you begin</H2>
      <ul>
        <li>You lose what was written after the backup. Check first that this is really what you want.</li>
        <li>Stop the application that uses the data.</li>
        <li>The damaged data is put aside first, not deleted. You need room for both.</li>
        <li>
          If you think that somebody broke into an application, do not restore its database this way. A backup can hold
          functions that run with full rights here.
        </li>
      </ul>
      <H2>Choose the backup</H2>
      <p>These commands take the newest backup, check it and list what it holds.</p>
      <Cmd id="restore-choose" />
      <Cmd id="restore-check" />
      <Cmd id="restore-contents" />
      <p>
        For an older one, list the folders, then type <code>SET=/var/lib/redgres/backups/sets/NAME</code>. For a copy
        from another server, fetch its folder first and name that. One from a file that you opened on the page{" "}
        <Ui>Backup and restore</Ui> has its folder in <code>/var/lib/redgres/opened</code>, and its{" "}
        <code>README.txt</code> says which file is which database. It was checked when you opened it: leave out the two
        commands that check the files and list them.
      </p>
      <Cmd id="backup-sets" />
      <H2>Restore one database</H2>
      <p>
        Name the file, and the shell says which database it holds. Look whether this server has all extensions that it
        needs. Then put the damaged database aside, and restore. Go on only when a command ended without an error. When
        the restore stops with an error, it deletes what it had begun, so you can put the error right and restore again.
      </p>
      <Cmd id="restore-name" />
      <Cmd id="restore-extensions" />
      <p>
        If one is missing and the console runs, look on its page <Ui>Extensions</Ui> first. Otherwise find the package
        and install it. If there is none for your PostgreSQL, the database needs a server with the version that the
        backup comes from.
      </p>
      <Cmd id="extension-package" />
      <p>Now restore:</p>
      <Cmd id="restore-move-aside" />
      <Cmd id="restore-database" />
      <p>
        If the first one says that a prepared transaction is using the database, end that transaction and put the
        database aside again.{" "}
        <DocLink to="restore" at="If a kept database cannot be deleted">
          A transaction that waits for its second half
        </DocLink>{" "}
        shows how.
      </p>
      <p>
        If the restore says that a role does not exist, the user was deleted as well. Bring it back, then restore again:
      </p>
      <Cmd id="restore-role" />
      <Cmd id="restore-role-opened" />
      <p>
        If it says <code>unrecognized configuration parameter</code>, this PostgreSQL does not have a setting of the
        database any more. The error names it. Among the commands below it, take the one with that name, and run it
        where the backup comes from, with <code>RESET</code> instead of <code>SET</code> and without the value. Then
        make a new backup there, and name its folder and file as above.
      </p>
      <p>
        Start your application and look at the data. If the project had been deleted in Redgres, its saved password is
        gone too: choose <Ui>Rotate</Ui> on the database.
      </p>
      <H2>Go back to what you had</H2>
      <p>
        If you cannot go on, or do not like what came back, give the database that you put aside its name again. First
        find its name in the list.
      </p>
      <Cmd id="restore-copies" />
      <Cmd id="restore-put-back" />
      <p>
        If your connection was cut while it restored, the new database is only half restored. Open a new shell, and run{" "}
        <Ui>Choose the newest backup</Ui> and <Ui>Name the file of the database</Ui> again. Take the same backup and the
        same file as before, because a backup that was made since may hold the half restored database. Then use these
        two commands, or put the half one aside as well and restore again.
      </p>
      <H2>Delete what was put aside</H2>
      <p>
        Do this only when everything is right: there is no way back. After several tries there are several copies, and
        some of them may be only half restored. So look into each one before you delete it. In a new shell, first run{" "}
        <Ui>Choose the newest backup</Ui> and <Ui>Name the file of the database</Ui>.
      </p>
      <Cmd id="restore-look" />
      <Cmd id="restore-delete-old" />
      <p>
        If it says that a subscription is using the copy, look into the copy again. Type{" "}
        <code>SET default_transaction_read_only = off;</code> there, then <code>DROP SUBSCRIPTION NAME;</code> with the
        name that <code>\dRs</code> shows.
      </p>
      <H2>A database with TimescaleDB</H2>
      <p>
        Hypertables come back neither with the page Backup and restore nor with the commands above. TimescaleDB
        describes its own steps:{" "}
        <a href={timescaleGuide} target="_blank" rel="noreferrer">
          Logical backup with pg_dump and pg_restore
        </a>
        . Begin there where the whole database is restored.
      </p>
      <ul>
        <li>
          Install TimescaleDB first, in the version that the backup was made with. <code>inventory.json</code> in the
          folder of the backup names it. If there is no package for your PostgreSQL, take a server with the version that
          the backup comes from.
        </li>
        <li>Make the user of the project the owner of the new database.</li>
        <li>
          The file is the one that <Ui>Show which file holds which database</Ui> names, or the one from a{" "}
          <DocLink to="open-backup-file">backup file that you opened</DocLink>.
        </li>
      </ul>
      <H2>Restore Redis</H2>
      <p>
        This replaces all keys and all users except <code>default</code>. Redis is away until the last command. Run{" "}
        <Ui>Choose the newest backup</Ui> first, in the same shell.
      </p>
      <Cmd id="restore-redis-prepare" />
      <Cmd id="restore-redis-load" />
      <Cmd id="restore-redis-start" />
      <p>
        Check it: Redis must answer NOAUTH, and <Ui>ACL users</Ui> must list your users. The old data stays in{" "}
        <code>/var/lib/redgres/redis/data.before-restore</code> until you delete it.
      </p>
      <p>
        The users have the passwords from the time of the backup. For one that you rotated or deleted since, Redgres has
        no password that works: choose <Ui>Rotate</Ui> on the user, and put the new URL into its application.
      </p>
      <Cmd id="redis-ping" />
      <H2>Restore the records of the console</H2>
      <p>
        This brings back the owner account, the domain settings and the audit list. It is needed only if the file is
        damaged. It does not touch PostgreSQL or Redis. Run <Ui>Choose the newest backup</Ui> first.
      </p>
      <Cmd id="restore-console" />
      <p>
        API keys that you deleted after this backup work again, unless you changed your Redgres password since. Open{" "}
        <Ui>API and MCP</Ui> and delete them once more.
      </p>
      <H2>On a new server, from your own copy</H2>
      <p>
        With a downloaded file, or a copy that Redgres sent away, this is easy: <DocLink to="move-server" />. If you
        have only a copy that your own command sent away, you also need the vault key and the guide{" "}
        <a href={recoveryGuide} target="_blank" rel="noreferrer">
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
        <li>
          Make a new backup. While a copy that you put aside is there, this command and the automatic backups end with
          an error, because a closed database cannot be saved. All others are in the backup.
        </li>
      </ol>
      <Cmd id="backup-run" />
    </>
  );
}
