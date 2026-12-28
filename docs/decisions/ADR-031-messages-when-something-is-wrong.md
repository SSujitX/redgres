# ADR-031: Messages when something is wrong

Status: Accepted
Date: 2026-12-28
Changes: [ADR-020](ADR-020-live-stats-and-server-care.md) (what the mark in the top bar counts). New requirement OPS-011.

## Context

Redgres knew when a service was down, a backup had failed or a disk was nearly full, and said it on a page. Who did not open the console did not hear of it. The mark in the top bar said **Healthy** while the last backup had failed, because it asked only whether PostgreSQL, PgBouncer and Redis answer. pgAdmin and Redis Insight were never asked at all: the mark called them reachable because an address was set.

Messages go to servers of others, with secrets of the owner, and carry news about this server. The console is reachable from the internet, so an address the owner may enter is also an address that somebody could make the server call.

## Decision

1. **One fixed list of checks, in the code** (`internal/watch`). The console goes through it every minute, all questions at once, each with a limit of its own. The owner sets no limits and writes no rules. The list and the limits stand in [OPERATIONS.md](../OPERATIONS.md#messages-when-something-is-wrong).
2. **A check has four answers:** good, bad, not known, and not there on this server. Not known changes nothing: a page that cannot be read is no alarm and no all-clear, also right after a start of the console. Something that is not set up is not looked at. Backups that are off are a choice.
3. **Nothing flaps.** A service counts as down after three looks in a row, and as back after five minutes in which it answered. When the same thing comes again within six hours, it is over only after an hour without it. So something that comes and goes all day is one message, a reminder a day and one end. A copy of a backup counts as failed after 45 minutes, because by then it was tried again twice ([ADR-030](ADR-030-copies-away-from-the-server.md)). A restore test that failed is over only when another one passed, and not with the next backup that nobody tested. A service that runs and refuses, because all its connections are in use or because it does not let the console in, is told as that and never with the advice to restart it. When it stops altogether after that, this is told too, once.
4. **Three levels.** `serious` is something that does not work or stops soon. `look` can wait a day. `note` is good to know and no fault, and is told once: a sign-in from a new address, or something the owner may have chosen, such as no copy outside of this server.
5. **Three messages:** when it begins, once a day while it lasts, and when it is over. What begins at the same look, or is due for a reminder, stands in one message. Each says what is wrong, since when, and what to do, and begins with the name of the server. It holds no password, no address with a secret, no name of a database, and no link: where the console is reached is nobody's business, and a mail with a link to sign in is what a thief would send.
6. **The same findings everywhere.** `GET /api/v1/status` carries them, for the console, for API keys with `platform.read` and for MCP. The mark in the top bar counts them ("Needs a look (2)"; a `note` does not count), Overview shows them as sentences with the page that helps, and the messages use the same sentences: `internal/watch/testdata/sentences.json` holds the table in Go and the one in the web client to each other.
7. **pgAdmin and Redis Insight are asked**, each on the loopback address, at the page they have for it. Where the server cannot ask one, because its address is not of this server, the word is "Set up" and no longer "Reachable".
8. **Six ways:** e-mail, Telegram, Discord, Slack, ntfy, and any other web address with a small JSON. At most five at once, each message to all of them. Each way remembers what it was told, so one that was away for an hour gets what it missed and the others hear nothing twice. A way that fails is tried again after one minute, then less often, at most an hour apart. After three failures that is a finding of its own, which the other ways are told.
9. **A sign of life for the case that the whole server is down.** The console calls one address of a watch service every five minutes. healthchecks.io, Better Stack and Uptime Kuma have a form of the call for "something is wrong", which it uses while a check of the level `serious` fails. Any other service gets no call then, and that is the alarm.
10. **One choice:** whether a sign-in from an address that was not seen in the last 90 days is told. It is on. Somebody whose address changes every day would otherwise learn to ignore the messages. On the first day of a server nothing is told, because every address is new then. IPv6 counts by its first 64 bits, and loopback is never new. That somebody typed the right password and did not get past the code of the second step is always told, already the first time, but only after five minutes, because the owner makes typing mistakes too ([ADR-032](ADR-032-second-step-at-sign-in.md)).
11. **The secrets are in one file,** `/var/lib/redgres/secrets/alerts.json` (`redgres`, 0600): passwords, tokens, and the web addresses, which are secrets for most services. They are never in the control state, in a log, in the audit log or in an answer. The page gets the server of an address and its last four letters. A secret that is not typed again stays only when it goes to the same server as before. The console takes one only over HTTPS or on loopback, so not on the setup address, where others on the way could read it.
12. **Neither the file nor the state is in a backup or in the file for a new server.** Who gets such a file could write to the owner in the name of the server. A new server would also send messages the owner did not ask for there, and the watch service would hear from two servers. The page says it, and so does the list of what is left to do after such a restore.
13. **Where it may connect to.** Only `https`, with the certificate checked, no redirect followed, no proxy. Mail goes over TLS from the first byte (465) or STARTTLS (587, 2525); a server that offers neither gets nothing. The address is checked after its name was resolved and right before the connection, so a name that leads to loopback, to a link-local address or to one where a hosting company tells a server its secrets is refused. A mail server or an `https` address in the own network works: it has to show a valid certificate for its name, and what answers without one gets nothing. For ntfy, a web address and the watch service the owner can tick that it is in the own network and goes without encryption: then `http` is allowed, and then *only* private addresses are. Requests are small, bounded in time, and nothing of an answer is shown, stored or logged but one of a list of codes, which the page has in words.
14. **Every change needs the owner password** and is an audit entry that names the kind of way and the server it goes to. A test needs none: it changes nothing and goes where the owner said. There are ten a minute. The routes are closed to API keys and MCP.
15. **State in a small file,** `/var/lib/redgres/alerts-state.json` (0600, no secret), written when it changes. After a restart of the console nothing is told twice, and what ended meanwhile is told as over. When the disk is full the file cannot be written; then the console goes on with what it has in memory, and the message about the disk still goes out.

## Consequences

- Who takes over the web process can read the secrets of the ways, send messages to the owner, and turn them off. The audit log shows a change in the console, not one of the file by such a process. The watch service is what notices a server whose console was silenced.
- The console now makes connections to servers in the internet by itself. Until the owner adds a way or a watch service there are none of these.
- When only the console is down, nobody but the watch service tells it. That is also so after a restart of the server when PostgreSQL or Redis does not come up, because the console does not start without them.
- The word **Degraded** is gone. The mark is no longer green while a backup failed, a disk is nearly full or an update has been waiting for two weeks.
- After a rollback to 1.5.1 nobody is told anything. That version leaves both files as they are, and the next update goes on with them.
- Port 25 is not offered. It needs a mail server of one's own, and most hosting companies block it.

## Alternatives

- **A program of its own for this**, or a timer of root. It would notice a console that is down, and still not a server that is down. The watch service does both.
- **Limits and rules the owner sets.** Everybody would have to understand them, and most would keep what is there.
- **A ready library for forty services.** A new dependency with many servers it may talk to. Six ways reach everybody, and a web address reaches the rest.
- **The secrets in the control state,** encrypted. The key would lie beside it, and the control state is in every backup.
- **The secrets in the file for a new server.** See point 12.
- **A message each hour while something lasts.** Then they are turned off after the first night.
