# ADR-030: Copies away from the server

Status: Accepted
Date: 2026-12-28
Changes: [ADR-025](ADR-025-backups-to-take-away-and-bring-back.md) (point 8: a password for a file that Redgres keeps; point 9: a second maker of the file), OPS-004. New requirement OPS-010.

## Context

A backup lies on the disk of the databases it was made from. Until now only two things took one away: the owner, who downloads a file and forgets it after two weeks, and a command of the owner that runs after each backup. That command has to be written, it gets the raw folder without the key of the vault, and the first page of a new server does not take what it sent. The owner asked for copies that go by themselves to a storage or to another server, are set up in the console, and bring a lost server back.

What makes this more than a form with fields:

- The secrets of the place and the password of the copies have to lie on the server, or nothing goes by itself at night.
- The web process is what an attacker reaches first. If it could say where copies go, it could send every backup of the future to itself.
- What the owner types is an address that a process of root then connects to.

## Decision

### What goes, and where

1. **The same file as a download**, made by the same code (`internal/backupfile`): locked with age, with the key of the vault in it. So the first page of a new server, **Upload a backup** and `redgres restore` take it. It is made while it is sent, from the folder of the backup, and never lies on the disk of the server a second time.
2. **One place**, of one of two kinds: a storage that speaks S3, or a server with SFTP. S3 has a small client of its own (`internal/copystore`): Signature 4, addresses with the bucket in the path or in the name, parts of 16 MiB (larger ones when a file needs more than 9,000), a checksum with each part, and up to six tries for each. SFTP is `github.com/pkg/sftp` over `golang.org/x/crypto/ssh`; the file is written under a temporary name and gets its own when all of it is there. S3 is HTTPS only, with the certificates that the system trusts.
3. **The name says what it is:** `redgres-SERVER-DATE-TIME-SENDER.age`. SENDER is a part of a hash of the machine ID. Redgres lists and deletes only files with its own SERVER and SENDER, so several servers share a bucket.

### Who does it

4. **A helper of root on a socket**, as the terminal has one: `redgres-copies.socket` (`root:redgres`, 0660) and `redgres-copies.service`. It knows seven requests: key, test, save, off, send, wake, password. It has one capability, to read the files of a backup, may write only its own settings and its record, and ends after a minute without work.
5. **The backup job asks for a copy at one place, after it has let go of its lock**, and does not wait. A copy never holds up a backup, and one that fails never makes a backup count as failed. When a new backup is there before the old one has arrived, only the newest waits: nothing is sent twice, and no queue grows. One by hand that stays here does not take the place of one that waits.
6. **Every backup that is good enough to be downloaded is sent**, also one without a database or whose test failed or did not run. It can be all that is left. Backups by hand go only when the owner wants it, or when nothing was sent to the place yet. One that is still being tested belongs to root and is not sent: until its end the one before it is the newest. **Only a newer one goes:** one that is not newer than the last complete copy, or whose date lies in the future, is not sent (point 9).
7. **A copy that fails is tried again** after 5 minutes, half an hour and 2 hours, and then with the next backup. After a restart of the server or of the helper the half-hour look of [ADR-027](ADR-027-the-owner-chooses-when-backups-run.md) wakes the helper, which goes on with the newest that goes by itself. The look does not wait for the helper, and starts a backup that is due first. What a copy that was cut off left behind is removed before the next one, and at once when the owner turns copies off.

### What protects it

8. **The secrets lie in `/etc/redgres/copies`** (`root`, 0700, files 0600): the place, its key, the password of the copies, and the private key for SFTP, which Redgres makes itself. They are never in the control state, in a backup, in the file for another server, in a log or in an answer. `README.txt` in the file does not name the place. A new server is told the place again.
9. **The helper checks the owner password itself**, against a hash of its own in that folder, with its own limit of wrong tries, before it saves another place, another password or turns copies off. It takes the hash when copies are turned on for the first time, and then nothing is taken away from anybody. So a web process that was taken over can neither lead copies elsewhere nor end them. It can ask for a copy, which goes where the owner said, and locked. It can also put a folder with any content and any date among the backups. With a date of long ago that would take the name of an old copy, or its day, and with one in the future it would push out the others. So only a newer one goes, none from the future, and a copy there with such a date does not count when old ones are deleted. What is there already it can lose only as fast as days pass. When the owner changes the password in the console or with `create-owner --replace`, the helper gets the new one; `redgres backup copies password` repairs what did not follow.
10. **A kept secret is used only for the same door:** kind, address, bucket or user, way to sign in and key of the server. For any other place it has to be typed.
11. **Addresses inside the server or its network are refused** after the name was looked up, at each connection: loopback, private, link-local with the address of the metadata, and the like. A public address of this server is refused as well: both ends of the connection then have the same address. One behind NAT or behind a proxy cannot be told from another server, and is taken. Root allows single ones in `/etc/redgres/copies/allowed-addresses`. A redirect is not followed.
12. **The key of an SFTP server is shown and accepted before anything is sent**, and pinned. Another key ends the copy.
13. **The secrets travel only over an encrypted connection.** On port 8989 the page shows the way through SSH in place of the fields.
14. **What the other side says is foreign.** Only a fixed code comes out of it, and the page has a sentence for each. The text goes to the journal of root. The journal takes only some hundred lines of the helper in 10 minutes, and the helper cuts long texts and names, so that nobody can push out the rest of the journal through it.

### What the owner sees

15. **A card on Backup and restore:** place, last copy, how long they stay. Setting it up has two steps: the place with **Test**, which writes, reads and deletes a small file and says in words what is wrong, and then the password of the copies, typed twice, with the box "I have saved it somewhere else". Each change asks for the owner password. **Copy now** does not.
16. **How long copies stay** is a number of days, or always. Of the last 48 hours every copy stays, before that the newest of each day with a copy. Days without one do not count, so after a break the old ones are still there. The last complete one and the last one whose backup passed its test are never deleted. With "always" Redgres deletes nothing and needs no right to: whoever takes the whole server cannot take the copies then.
17. **Overview has one line when no copy is outside**: neither sent, nor taken by the command of the owner, nor downloaded, for 7 days, or for a day more than the schedule leaves between two backups. The age of a new server counts from its installation.
18. **The command of the owner** (`REDGRES_BACKUP_OFFHOST_COMMAND`) stays as it was. Both can run.
19. **In a shell** there are `redgres backup export`, which writes the locked file to a disk or a pipe, `redgres backup copies`, which says how it stands, and `redgres backup fetch`, which brings a copy back, goes on after a break, and asks for the place on a server that does not know it.
20. API keys and MCP read the state with that of the backups. All else is closed to them.

## Consequences

- **Who is root on the server** can read the password of the copies and the key of the place, and delete what the key may delete. Against that only a key without the right to delete helps, with "always" and a rule at the storage.
- **Without the password every copy is worthless.** Redgres has it, so a server that lives can show nothing but send new ones; the password has to be with the owner. That is why the box has to be ticked.
- A new password of the copies counts for new ones, and the newest backup is sent again, until that one has arrived, also after a try that failed. Those from before open with the old one.
- The upload costs what a backup weighs, each time: the file is locked, so nothing can be left out because it is there already. Who needs that sets a command with restic.
- Locking takes 128 MB of memory for a second. The unit has a limit of 1 GB.
- **After a rollback** to 1.5.1 its installer removes both units, no copies are sent, and `status.json` of the backups stays readable for it. The settings of the copies stay in their folder, and the next update sends again.
- `github.com/pkg/sftp` and `github.com/kr/fs` are new in the program ([COMPATIBILITY.md](../COMPATIBILITY.md)).

## Alternatives

- **The backup job sends the copy itself**, as it runs the command of the owner. The job holds the lock of backups and restores, so a slow line would block both for hours, and it would need the network, which it does not have today.
- **The web process sends it.** It would hold the key of the place and the password, which is the case that point 9 is about.
- **The SDK of Amazon, or rclone.** Ten times the code for four requests, or one more program to keep up to date on seven systems.
- **A copy that every storage can lock itself** (encryption on the server side). The provider then has the key.
- **A key pair in place of a password**, so that the server can lock but not open. Better against point one of the consequences for old copies, but the owner then has a file to keep, and the first page of a new server and the download would work differently.
- **Several places.** One that works is worth more than three that nobody looks at. The command of the owner can serve a second one.
- **Asking the web process whether the owner password was right**, as the backup job does for a restore. Then point 9 would not hold.
