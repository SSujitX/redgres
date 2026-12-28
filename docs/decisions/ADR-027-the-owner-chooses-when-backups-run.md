# ADR-027: The owner chooses when backups run

Status: Accepted
Date: 2026-12-27
Changes: [ADR-025](ADR-025-backups-to-take-away-and-bring-back.md) (a backup every night, points 4 to 6, and for how long it is kept), OPS-004
Changed by: [ADR-034](ADR-034-what-one-failure-costs-and-several-backups-a-day.md) (several backups a day: points 1, 9 and 12, the alternative "Several times a day", and what a rollback does with that choice)

## Context

Until now a full installation made a backup every night, between 02:30 and 03:00, and kept them for `REDGRES_BACKUP_KEEP` days. Who wanted another time, only some days or no backups at all had to sign in as root and change a unit of systemd. The console could not even say when the next one comes. The owner asked to choose all of this on the page **Backup and restore**.

The timer belongs to root, and the web process has no rights on the server. It should not get any for a choice of days and hours. And part of what can be chosen takes protection away.

## Decision

1. **The owner chooses four things:** automatic backups on or off, on which days of the week, at what time (in half hours), and for how many days backups are kept (1 to 365). Without a choice everything is as before: every day at 02:30, kept for `REDGRES_BACKUP_KEEP` days, which are 7 when nobody changed it.
2. **The console writes a small file, and a root job decides.** The file is `/var/lib/redgres/backup-schedule.json` (`redgres`, 0600). The web process writes no unit, does not call `systemctl` and gets no right. The job follows no link, reads with a limit, and takes the file only when everything in it is a choice that the page offers.
3. **This file is the only place of the choice.** It is not in the control state, not in a backup and not in a file for another server, so there is no copy that can say something else. A new server begins with the default.
4. **The timer ticks every half hour, whatever is chosen.** `redgres-backup.timer` starts `redgres-backup-due.service`, which asks one question: has a chosen moment passed that no automatic backup has served yet? Only then does it start `redgres-backup.service`. So a backup begins about a minute after the chosen time at the latest, and not up to half an hour later. One that was missed because the server was off is made up for at the next look, and one that is due while a restore runs waits for it, as before. When the restore takes longer than that wait, or the server goes down meanwhile, the backup did not begin and is still due, unless the owner ended it. One that a restart of the server cut off is still due as well.
5. **The question has a unit of its own.** `systemctl start redgres-backup.service` makes a backup at once, as before, also when automatic backups are off. And a backup that failed stays failed for systemd until the next one. With one unit for both, the next look with nothing to do would have covered it half an hour later.
6. **A choice counts from the moment it is saved.** Who saves 14:00 at 15:00 does not get a backup at once. A backup by hand that worked counts for the chosen moment before it, as it did.
7. **The time is that of the server**, as it was with the timer, and not that of the browser. A backup keeps its hour when summer time begins or ends, and on such a day there is exactly one, on that date. The page names the time zone and says what the time is for the owner. Who changes the time zone of the server does not have to restart anything for this.
8. **Every change needs the owner password.** Off, fewer days of the week and fewer days kept take protection away. A list of the changes that are harmless would be one more thing that can be wrong, so the password is asked for all of them. API keys and MCP cannot change it. Each change is an audit entry, `backup.schedule`, that says in words what was chosen.
9. **The number of days chosen in the console goes before `REDGRES_BACKUP_KEEP`.** The variable counts until the owner saves a choice. Fewer days delete older backups with the next backup and not at once. What always stays is as it was: the two newest, the newest that passed its test, the last good one of each database, and that of a deleted database for 30 days.
10. **A file that is broken** means the default schedule, and nothing is deleted because of its age until it is right again. Damage must neither end the backups nor decide which ones go.
11. **Off is a choice and not a fault.** Overview says nothing about it. The page shows it, marked like something to look at.
12. **A backup is overdue when a chosen moment is 12 hours or more ago and there is none since.** With every day these are the 36 hours of before. With Sundays only, nobody is warned on a Friday. The server says it, from the same list of backups for both, so the page and Overview cannot disagree. A backup that is still being made or tested does not count yet.
13. **Root has the last word.** When `redgres-backup.timer` was disabled on the server, updates leave it off, and the console cannot turn it on. The page then says "Stopped on the server" and shows the command.

## Consequences

- **Whoever takes over the web process** can turn the automatic backups off or keep fewer of them. It could delete backups before ([ADR-025](ADR-025-backups-to-take-away-and-bring-back.md), "What it costs"). A change in the console is an audit entry, but such a process can write the file without one. Who needs to be certain sets the command that copies each backup off the server ([BACKUP_RECOVERY.md](../BACKUP_RECOVERY.md) section 5) and watches at the other end that copies arrive.
- `systemctl list-timers redgres-backup.timer` shows the next half hour and no longer the next backup. `redgres backup status` says it in its first line.
- One that failed is not tried again before the next chosen moment. With one day in the week that is a week. The page and Overview say that it failed, and **Back up now** makes one.
- Days without a backup do not count, as before. With Sundays only, "7 days" are the last seven Sundays.
- Deleting a database asks for a backup from the last 24 hours ([ADR-011](ADR-011-drop-backup-gate.md)). With only some days, or off, the owner often has to choose **Back up now** first.
- Who changed the timer with a file of their own keeps that file. It can hold the look back, so a backup comes later than the page says. `systemctl revert redgres-backup.timer` removes it.
- **After a rollback** to 1.4.0 or older, that version backs up every night at 02:30 again, on each day, also when the owner had turned it off, and keeps by `REDGRES_BACKUP_KEEP`. So when the owner had chosen more days than that, its next backup deletes the older ones. The installer says both when something was chosen, with the line for the settings file that keeps them. The file with the choice stays, and the next update brings it back into force. The nightly timer is put in place before the older version is, because it works with both: a rollback that is cut off leaves a server with backups.

## Alternatives

- **The timer is written anew for each choice**, as a file below `/etc/systemd/system`. Who may write units and have them loaded is root. A helper that does it for the web process is one more root job, and the choice then stands in two places.
- **The web process keeps the time itself.** No backups while the console is down, and that can be the day on which one is needed.
- **The choice in the control state, with a copy for the root job**, as for the space of the logs ([ADR-018](ADR-018-space-for-logs-and-records.md)). Two places that can differ after a restore or a rollback. Here nobody but the job and the page needs it.
- **cron.** It is not on every system, and it needs the same rights to be changed.
- **Several times a day.** Nobody asked for it, and **Back up now** is there. Who has to get back to a chosen minute needs the write-ahead log of PostgreSQL (point-in-time recovery), which is another thing.
- **The password only for a choice that takes protection away.** Another day or another hour is neither more nor less, and the rule would have to know that.
