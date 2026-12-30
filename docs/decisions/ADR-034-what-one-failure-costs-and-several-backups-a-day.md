# ADR-034: What one failure costs a backup, and several backups a day

Status: Accepted
Date: 2026-12-28
Changes: [ADR-025](ADR-025-backups-to-take-away-and-bring-back.md) (points 4, 6 and 9), [ADR-027](ADR-027-the-owner-chooses-when-backups-run.md) (points 1, 9 and 12, and the alternative "Several times a day"), OPS-004

## Context

A backup was all or nothing. A Redis that somebody had stopped, or one that ended while it wrote its file, cost the backup of every database, night after night. So did a disk that had room for the backup, but not for its restore test. And the rule about old backups kept only the newest of a day: two by hand before an experiment deleted the good one of the night.

The owner also asked for more than one backup a day. ADR-027 had left that out because nobody had asked.

Version 1.5.1 has to live with every file that is written now, because the owner can go back to it. Its manifest is read strictly: a field that it does not know makes the whole backup unreadable for it. Its other files are read with unknown fields left out.

## Decision

### What one failure costs

1. **A failure costs its own part.** When Redis or the records of Redgres cannot be saved, for whatever reason, the databases are saved, tested, copied off the server and used all the same. Only PostgreSQL itself, a disk without room for the backup, or somebody who stops it ends a run. What was half written is removed.
2. **The backup says what it is without, and why**: `without` in its `inventory.json` and in `status.json`, with the part (`redis`, `records`) and the reason in the words that a run had before. The list, the last backup on the page, Overview, the download and its `README.txt`, a server that opens the file, `redgres restore` and `redgres backup status` all repeat it. The manifest stays as it is.
3. **The run counts as failed**, with the reason that it had before, so systemd, the page and Overview say that something is wrong. The restore test of the databases keeps its own result, and the deletion of a database asks only for that ([ADR-011](ADR-011-drop-backup-gate.md) names nothing else).
4. **A restore of everything goes on without the part.** The command says before the first question that Redis, or the old account and its log, is not in the file. The Redis of the new server stays as it is, and there is a new account. A part that is only gone, without a word in the inventory, is still damage, and the file is refused.
5. **A Redis whose copy does not load in the test** makes the run fail as before, and the databases keep their good result. Too little memory for the test copy of Redis is no failure: the test of Redis is left out, and the backup says so.

### Room

6. **A backup asks for its own room, and not for that of its test.** When only the test does not fit, the backup is made, and it says "Not enough room for the test". The databases are tested one after the other, the smallest first, and each copy goes before the next one comes. So everything that fits is tested, and only what does not is left out, by name (`untested`).
7. **What was not tested is no evidence.** It opens no deletion of a database, it does not count as the last good one, and it takes the place of none that does. `current.json`, which the deletion of a database asks, stays on the newest backup that was tested while that is younger than 24 hours. A refusal says that nobody tested the backup, and not that it failed.

### Which ones stay

8. **Everything of the last 48 hours stays.** After that one for each of the chosen number of days, as before, but it is **the newest that the timer made**, and one by hand only on a day without one. What stayed in any case stays: the two newest, the newest that was tested, the newest with Redis and the newest with the records, of both also the newest whose copy loaded in the restore test, the last good one of each database, that of a deleted database for 30 days, and the one in `current.json`.
9. **When there is no room, the ones that stay only because of these 48 hours go first**, the oldest first, and only as many as are needed. None goes when all of them together would not be enough. One that is being sent or downloaded gives its room back only when that has ended, so what is free is measured after each round, and the next ones follow. On a disk without a free byte the run makes this room first, and only then writes down that it began. When what is full is another disk on which it has to write, none goes.
10. **By hand nothing is deleted that the owner has not read.** The page names the backups that would go and asks for the password. The request carries their names, the server compares them with the rule at that moment, and the job deletes only those of them that its own rule can spare. Where only the test has no room, the owner can keep them all and leave the test out.
11. **The rule stands in one place** (`internal/backupwork/retention.go`), and the job and the console both ask it.

### Several a day

12. **"How often on such a day": once, or every 12, 6, 4, 3 or 2 hours, or every hour**, counted from the chosen time in both directions within the day. The chosen days, the time in half hours and the timer that looks every half hour stay as they are. On the day when summer time begins or ends each time on the clock that exists comes once.
13. **The full restore test runs once a day**, with the first backup at or after the chosen time. The others are saved and say "Not tested", without a warning. One by hand is always tested. A test that failed is the one of the day too, and stays in view until another one passed: `last_restore_test` in `status.json` keeps it, with Redis in `parts`. One that had no room for anything does not count, so the next backup tries it again.
14. **A backup is overdue** 12 hours after a chosen moment with one or two a day, and 6 hours after it with more. One that was missed is made up for once, not once for each moment.
15. **The choice is one more field, `every`, in `backup-schedule.json`.** Without it there is one a day, so the file of 1.5.1 means what it meant.

### After a rollback to 1.5.1

16. It leaves out `every` and makes one backup a day at the chosen time, on the chosen days, and keeps as many days as were chosen. Its rule keeps the newest of each day, so of several on one day it deletes all but one. It never deletes the newest that was tested or the last good one of a database. The next update brings `every` back into force.
17. A backup without Redis or without the records is not in the list of 1.5.1, because that version takes it for damaged. It is not deleted for that, it still opens the deletion of a database, and it is in the list again after the next update. Of a database for whose test there was no room, 1.5.1 says that the test failed. A file of such a backup opens on a server with 1.6.0 or later.

### What a power cut costs Redis

18. **Redis leaves out a damaged end of its file, and starts.** A power cut can leave zeros there, and with them Redis ends at every start until somebody repairs the file. With `aof-load-corrupt-tail-max-size 16777216` in `/etc/redgres/redis.conf` it cuts the file at the first place that it cannot read, when less than 16 MB stand behind it, and its log says where. A new installation has the line. An update adds it without restarting a Redis that runs, and leaves alone one that the owner wrote. It does so before the new version starts, because that one may need Redis, and one that ends at every start is started at once with it.
    - It is a plain number, because Redis does not start with `16mb` here. The series 8.2 does not start with the line at all, so it is there only for 8.8 and 8.12. It comes when a restore makes Redis one of them, and a repeated installation with 8.2 takes it out.
    - The way back to a version before 1.6.1 takes our line out, because that version does not do what point 19 says. A Redis that ends at every start keeps it: it needs the line to come up. One that already came up with it writes its file anew on the way back, or the owner reads the command for it.
    - Why not one page of 4 KB: on two rented servers (ext4), with some eighty power cuts and crashes while Redis wrote, the zeros were always the rest of the last page, with nothing behind them. But Redis does not count the zeros. It counts everything behind the last whole command. One command of 200 KB whose last page is zeros needs a limit of 200 KB. 16 MB is about what a busy Redis writes in two seconds, and that is what a power cut may cost anyway (`appendfsync everysec`).
    - **It has a price.** Everything behind the damage goes, also what is good. When a broken disk damages the middle of a small file, that can be most of it, and nobody is asked. The other way is a Redis that is away until the owner finds the command. And Redis does not notice zeros inside the last value that was written: that one can be damaged.
    - The worst case is something behind the end of the first part of the data, `….base.rdb`, when that is smaller than 16 MB. Redis then cuts that whole file to nothing, and with the second start it runs without all keys that were in it. A power cut does not do this, because Redis brings that file onto the disk before it uses it. A broken disk could, and then a backup brings them back.
    - It still refuses more than 16 MB behind the damage, damage inside the first part of its data, the list of its files, and zeros inside the name of a command. [OPERATIONS.md](../OPERATIONS.md#redis-does-not-start) has the repair.
19. **After such a start Redis writes its file anew.** The end can be in the middle of a transaction. Redis then goes on writing behind the open transaction, and its next start drops all of that, hours or days of it. It does this without the line as well, when the file only ends too early. So the job that looks after the server reads the log of Redis and sends `BGREWRITEAOF`. It does that as well when the log does not have this start: Docker shows nothing behind a place in its own log that the same power cut has damaged.
    - It is the first thing that the job does after a start of the server, before it looks for updates, and also after every action from the page. It waits for a Redis that still reads its data, but lets go when the owner asks for something or a restore waits, and at once when Redis ends again and again. The job that restores starts this one again when it is done.
    - It looks at the room first. The new file stands beside the old one until it is whole, and PostgreSQL stops on a disk that is full. So with less room than Redis has in memory and 256 MB more, Redis is not asked.
    - Before the job itself restarts Redis, the server or Docker, and before it waits for a backup, it makes up for it and waits until the new file is there. When Redis cannot write it, mostly because the disk is full, nothing is restarted, and the page says so.
20. **An image is on the disk before it is used** (2026-12-30, for 1.6.3). Docker does not wait for the disk when it unpacks an image. In the rehearsal a virtual machine lost its power a few seconds after Redis Insight had come. Its image then had files with nothing in them, its container ended at every start, and a new download took the damaged layers as they were. So whatever downloads an image for Redis or the two tools waits for the disk before a container of it starts. An installation that goes on after a restart of the server loads all images again ([INSTALLER_SPEC.md](../INSTALLER_SPEC.md)).

## Consequences

- **Several backups a day need room.** All of two days stay: with one every hour these are 48. The window says so with the size of the last one. When the disk is full, the oldest of them make room, so the owner has fewer steps back, and never no backup.
- A backup without Redis is not "all of this server". The page stops saying that everything is saved until there is one again.
- A Redis that is stopped on purpose, for good, leaves a backup that fails each night and still holds everything else. Overview says so each day.
- For up to a day the newest backup can be one that opens no deletion of a database, while an older one does. The page offers that one for the download.
- The databases that somebody made by hand are still not in the file for a new server (ADR-025, point 9). They are now named in the list and in the window of the download, with the way to hand them over to Redgres. Overview says how many there are and leads there: its sentences are those of the messages, which name no database ([ADR-031](ADR-031-messages-when-something-is-wrong.md), point 5).
- **A download still starts again from the beginning after a break** (ADR-025, point 11). The file is locked while it is sent, with a new random key for each download. Going on in the middle needs that key and the state of the cipher kept in the memory of the web process for as long as a download can take, and a link that works more than once. The library for the format has no way to begin in the middle, so the encryption would have to be written here. The other way, a finished file on the disk, needs the room of a second backup.

## Alternatives

- **A new manifest version with these fields.** 1.5.1 could not read one backup of 1.6.0, and after a rollback it would refuse the deletion of every database and delete by a list with holes.
- **The run counts as good without Redis.** Nobody would look, and one day the old Redis dump is gone.
- **A test of the largest database first.** When it does not fit, everything after it would still have to be tried, and the failure costs the time.
- **A test for each of several backups a day.** It restores all databases each time, for hours on a large server, and the backups of one day differ little.
- **A second timer for the hours.** Two answers to the question whether a backup is due.
- **`redis-check-aof --fix` before every start of Redis** instead of the line of point 18. It cuts the last value as well when that is damaged, but it reads the whole file once more, knows no limit, and needs a container of its own at each start.
- **Fewer hours of "everything stays" as a setting.** One more number that the owner has to understand. The room decides it by itself.
- **To write the log of PostgreSQL continuously** (recovery to a chosen minute). It is another thing, and not part of this.
