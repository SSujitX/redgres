# ADR-016: A terminal and the server's logs in the console

Status: Accepted
Date: 2026-12-23

## Context

The owner wants to administer the server without SSH: run any command from the console after entering a password, read every log one by one, and find every command in the documentation.

A terminal on this server is a root shell. `redgres.service` runs as the user `redgres` in a read-only system, on purpose: a fault in the web process must not own the server. Until now nothing in the console could run a command that someone typed.

## Decision

1. **Scope.** The console gets a terminal (a root login shell) and a page that reads the logs of this server. Everything else keeps its rules: no other route runs SQL, Redis commands or shell commands that someone typed.
2. **Two small root helpers instead of a stronger web process.** `redgres.service` keeps its user and its sandbox and gains no privilege. `redgres-terminal` and `redgres-logs` are the same binary, started by systemd from Unix sockets in `/run` that only root and the user `redgres` can open. Each helper also checks the user ID of the caller.
3. **The terminal has a password of its own, and the root helper checks it.** The Argon2id hash lies in `/var/lib/redgres-terminal`, which only root can read or write. The web process cannot read, replace or skip it. The owner password would not do: the web process can rewrite its hash in SQLite. Five wrong passwords in a row lock the terminal, for one minute at first and up to fifteen, and that count survives restarts.
4. **Off until root turns it on.** `redgres terminal on` sets the password on the server, once. `redgres terminal off` ends the open shell and removes the password. The helper also reads the password file every five seconds: when it is gone the shell ends, and when the password changed the page is locked. So the command works even while the web process keeps the helper busy. The console cannot do either; it shows the command.
5. **Only over an encrypted way.** The terminal answers when the console is opened over HTTPS, or from this server itself (an SSH port forward). The first-run address on port 8989 is plain HTTP and never gets a terminal.
6. **The password is asked for at every connect.** Opening returns a random key that lives in the memory of the page. The key reconnects the same page for two minutes after a lost connection, so a network change or an update of Redgres does not end the work. A reload, another tab, or thirty minutes without typing ask for the password again.
7. **One shell at a time, and it is not killed by a lost connection.** Without a viewer an idle shell ends after an hour. A shell that still runs a command is left alone until the command is done. After 24 hours a shell ends in any case. Opening it elsewhere takes it over.
8. **Every request keeps the rules of the console.** Session, capability, CSRF for the opening, exact Origin for the WebSocket. The WebSocket address holds nothing secret; the key is its first message. The stream ends within 15 seconds after the console session ends.
9. **What is recorded.** Opening (also refused), taking over and ending are audited with actor, client address and outcome. The helper writes the same events to the journal, where the web process cannot change them. What is typed and what the shell prints is recorded nowhere by Redgres. The shell keeps its usual history file.
10. **Logs are a fixed list.** The page asks for a source by its name from a list in the code. No path, unit, container or option comes from the browser. The helper only reads, runs in a sandbox without network, and returns bounded pages.
11. **Secrets in logs are blanked** before they leave the helper: passwords in SQL and in URLs, tokens, authorization headers, SCRAM verifiers. This finds known shapes. The values of bound parameters are blanked as a whole, and so is everything after a comment that stands where a password should. PostgreSQL logs the text of failed statements, and with it rows (`DETAIL`) and the arguments of functions (`CONTEXT`), so project data can appear in a log. A secret in a place without a name next to it is not recognised.
12. **Dependencies.** `github.com/coder/websocket` 1.8.17 (ISC, no dependencies) and `@xterm/xterm` 6.0.0 with `@xterm/addon-fit` 0.11.0 (MIT, no dependencies). A terminal emulator and a WebSocket parser of our own would be more code to get wrong. The pseudo-terminal needs no library. The content policy of the console stays as it is; the styles xterm would inject go through constructed style sheets.

## Consequences

- Whoever has the way to the console (Cloudflare Access), the owner password **and** the terminal password has root on this server. That is what an SSH login gives as well, but it is one more way in. An owner who does not want it leaves the terminal off.
- The separate password protects a server whose web process was taken over **until** the owner opens the terminal: a web process under foreign control can read what the owner types from then on, the terminal password included. Cloudflare ends the TLS connection of the browser and could read it too.
- Turning the terminal on needs one command on the server. The installers print it.
- A shell that was opened from the console is a child of the helper, not of `redgres.service`. Updating Redgres from the terminal therefore works. Uninstalling from it does not, and `uninstall.sh` refuses there.
- Processes started with `nohup` or in `tmux` stay after the shell ends, as with SSH.
- After a rollback to a release without the helpers their units are removed and the pages are gone. The password file stays for the next update.
