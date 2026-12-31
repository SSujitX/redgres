# ADR-038: Root holds the ports of the console

Status: Accepted
Date: 2026-12-30
Changes: [ADR-012](ADR-012-ui-bootstrap.md) and [ADR-014](ADR-014-expert-tool-launch.md): not the console opens its ports, but root. [ADR-024](ADR-024-setup-address-until-the-domain-works.md) stays as it is: the setup address closes for good at the same moments as before

## Context

The console opened its ports itself, as the account `redgres`: `127.0.0.1:8790`, the doors of pgAdmin (`127.0.0.1:5050`) and Redis Insight (`127.0.0.1:5540`), and on a new server the setup address on port 8989. While it restarts, these ports are free. That happens at every update, after a crash, and at every start of the machine. None of them is below 1024, so any account of the server can take them, for example that of a hacked website.

The Cloudflare tunnel and an SSH tunnel then lead the owner to that program. It shows a sign-in page that looks right, at the right address and behind Cloudflare Access, and gets the password, the session and the tickets of the two tools. A security test of 1.6.2 did this, and a second tester repeated it.

## Decision

1. **Root holds the ports, by socket units of systemd**: `redgres-console.socket`, `redgres-pgadmin.socket`, `redgres-redisinsight.socket` and `redgres-setup.socket`. They are there before the ordinary services at a start of the machine, and stay while the console restarts, crashes or is stopped.
2. **No request starts the console.** An ordinary socket unit starts its service at the first request, also in the middle of an update, or after the owner stopped it. Here `Service=` names a unit that does nothing, `redgres-ports-idle@NAME.service`, and `redgres.service` takes the sockets with `Sockets=`. At the first request that nobody takes, systemd starts the unit that does nothing. That one counts as running from then on, so systemd is satisfied, and the request waits in the socket. Each socket has one of its own, because systemd does not open a socket whose service runs already.
3. **The console uses a passed socket only when it is an address of its settings.** It goes by the address and not by the name of the socket. A socket that is not in the settings is closed, and an address without a socket the console opens itself, as before. So development, tests and two consoles on one machine need no systemd. On a server the log then has a warning.
4. **The sockets follow the settings.** Before every start of the console, `redgres-ports.service` runs `/usr/libexec/redgres/ports.sh` as root. It writes one socket unit for each address in `/etc/redgres/redgres.env` and removes what is not there any more. The web process can write to that file, so root takes only addresses in numbers with a port from 1024 on, and only loopback, except for the setup address. It leaves every other address to the console.
5. **The setup address goes with its firewall rule.** The root helper removes the rule first and closes the socket after that: from then on any account can take the port, and other computers must not reach that one. The marker `bootstrap.closed` keeps the script from making it again, and the unit itself from starting.
6. **While the console is stopped, requests wait.** To refuse them, root would have to give the port away, and then somebody else could have it. When the console is back, it answers them.
7. **A request of somebody who gave up is not carried out.** Without this rule, a click on **Delete** in a page that was closed long ago would count once the console is back. So the console drops a connection that the other side has closed and that has said nothing for a second.
8. **The check of an update does not take a waiting request for a healthy console.** While root holds the port and `redgres.service` does not run, the check does not ask and counts that as no answer. It also ends after its time when the console takes requests and does not answer.
9. **An older version gets its ports back.** It opens them itself, and would find them taken. The script asks the program: only one whose `redgres help` names `LISTEN_FDS` gets sockets.
10. **When another program has a port**, root cannot take it. The log and the installer name the program, its process and its account. An update stops there when it is the port of the console or the setup address, without which the console does not start. It says not to sign in there, and puts the former version back. The checks of the installer never take the answer of a program of another account for that of the console.
11. **A console that ends answers the connections that it has already taken** (added 2027-01-01, `internal/lastanswer`). It answers the request of each new one if it comes within the limit: 10 seconds for all, and 3 for the setup address and for the doors of pgAdmin and Redis Insight, which were cut off before. The setup address ends after the console, so that a last sign-in over the domain still closes it for good ([ADR-024](ADR-024-setup-address-until-the-domain-works.md)). A request can begin in these seconds and be cut off by the limit, like one that was already in work. A kept connection between two requests, such as those of the tunnel, is closed at once, as every web server does it. A request that comes in that instant gets no answer and is not carried out.

## What was measured

In containers with systemd 249 (Ubuntu 22.04), 252 (Debian 12, AlmaLinux 9), 255 (Ubuntu 24.04), 257 (Debian 13, AlmaLinux 10) and 259 (Ubuntu 26.04):

- An ordinary account tried about a million times to take one of the ports while the console restarted, was stopped, was killed, and did not start. It got none. On Ubuntu 22.04 and 26.04, Debian 13 and AlmaLinux 9 and 10 it also got none in 10 to 11 million tries during an update, a rollback, 40 starts that failed, and a flood of connections at the stopped console. With 1.6.2 the program of the rehearsal took all four. An ordinary service that tried from the start of the machine on got none either, in 2.5 million tries. The sockets were there 2 to 21 ms before it ran.
- Requests during a restart, and after `kill -9`, were answered.
- Later, with the published 1.6.3 on virtual machines, one request in 224 restarts was closed without an answer. The console that ends had already taken the connection, and the server of Go closes a connection whose request it reads after the end began (`net/http`, `Server.Shutdown`). The request is not carried out. After 1.6.4 this was repaired, see point 11.
- With the application alone, an update or a rollback left the console without an answer for one to three seconds.

On the virtual machines of the rehearsal, with SELinux where the system has it, 1.5 to 5.9 million tries on each took no port. On AlmaLinux 9, Debian 13 and Ubuntu 22.04 this was also done after an update from the published 1.6.2 with both tools, across restarts of the machine, and with IPv6 turned off in the kernel. An update left the console without an answer for 6 to 24 seconds there. In this time the installer also sets up pgAdmin, Redis Insight and the root jobs, as it did before. The rehearsal repeats all of this ([TESTING.md](../TESTING.md#rehearsal-of-a-system)).

## What it costs

- **`systemctl stop redgres` does not free the ports**, and systemd warns that the sockets are still there. A browser then waits instead of getting an error, and Cloudflare shows its own error page after a while. [OPERATIONS.md](../OPERATIONS.md#the-ports-of-the-console) has the command that frees them.
- **The first update to this version has a gap** of about a second. The old console has to give its ports free before root can take them, and a program that already waits for this moment is faster. Point 10 is for that. A shorter gap would not stop such a program.
- **At a changed address, too**, the first start can find another program there. At the port of the console and at the setup address the console then does not start until that program is gone. A door of one of the two tools is missing until the next start.
- `ss -lntp` shows both `systemd` and `redgres` at each port.
- **A console that is already taken over can give its own ports free from the inside**, with `shutdown(2)` on the sockets that systemd passed it. It does not get them back by itself: the socket unit goes to `failed`, and `ports.sh` binds the port again at the next `systemctl restart redgres`, where point 10 names a program that holds it by then. A close that the taken-over console could not undo at all would need a root-owned Unix socket that the tunnel and the gates connect to, which is a larger change left for later.
- **The marker that the setup address is closed for good belongs to root.** A console that somebody took over could delete a marker of its own in `/var/lib/redgres` and have the port made again at the next start ([ADR-024](ADR-024-setup-address-until-the-domain-works.md)). So the root helper that removes the firewall rule makes it a file of `root:redgres 0640`, and every install, update, rollback and way back does the same with a marker that an older version left (`redgres_own_closed_marker`). Whatever lies at that name counts as closed. A marker of root is never touched again: the console can start the helper whenever it likes, and taking the marker away to write it once more would give the console a moment without one. Anything else is replaced and never changed in place, because it could be a link by then: through an unpredictable `mktemp` name and one `mv -fT`. A directory has to go first and is tried again; when that fails, the helper fails too and its request stays. This rests on the state folder being `1770 root:redgres` on a full install (the containers make it so). The application alone, and a release from before that folder, keep a folder of `redgres`. Root writes no marker there: no file in it is safe from the console, and a link in the place of root's new file would lead its `chown` and `chmod` to any file of the server.

## Update and way back

An update puts the units in with the new program, as soon as the old console has stopped. A rollback to 1.6.2 or older with the installer of the newer version, which is the command that the update prints, removes all of it before the old console starts. So does an update that failed.

The installer of 1.6.2 or older, used to go back, knows nothing of it. Then `redgres-ports.service` is still there, sees that the program is old, and closes the sockets before that console starts. Four files stay and do nothing: `ports.sh`, `redgres-ports.service`, `redgres-ports-idle@.service` and `redgres.service.d/redgres.conf`. The next update takes them over. The old version has the old fault again, on every way back.

Every combination was tried with the published 1.3.0, 1.5.1, 1.6.0, 1.6.1 and 1.6.2: forward, back with the new installer, back with the old one, forward with the old one, and a new version that does not start.

## Alternatives

- **An ordinary socket unit with `Service=redgres.service`.** Every request in the middle of an update starts the console with half of its files, and nobody could stop it: the tunnel asks all the time.
- **Fixed socket units in the release.** They cannot follow the settings, and a server with another address would lose its console at the update.
- **`Sockets=` in `redgres.service` itself.** An older installer writes that file again and starts its console with the sockets still held. The drop-in stays beside it and gives them back.
- **`ExecStartPre=+` in `redgres.service`** instead of a unit of its own. It would run as root with the environment of the web process, which the web process can write: `LD_PRELOAD` is one line.
- **Ports below 1024.** Only root can open them, and the console would need `CAP_NET_BIND_SERVICE`. The tunnel, the SSH commands and the settings of every server would change, and websites use 80 and 443.
- **`net.ipv4.ip_local_reserved_ports`.** It only keeps the system from handing the port out by itself. A program that asks for it gets it.
- **A firewall rule that lets only some accounts talk to the ports.** It would protect the way to the console, not the port, and Redgres turns on no firewall ([ADR-021](ADR-021-systems-redgres-runs-on.md)).
- **Taking the open sockets from the running old console**, with `pidfd_getfd`, to close the gap of the first update. That would be a program of its own for one second in the life of a server.
- **Raising `net.ipv4.ip_unprivileged_port_start` above the ports** during the first update. It would close the same gap. But until it is set back, no program without root rights on the server can open any port below it, and when the update is killed in between, that lasts until the next start of the machine.
