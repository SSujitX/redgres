# ADR-032: A second step at sign-in, and a better brake on guessing

Status: Accepted
Date: 2026-12-28
Changes: [ADR-005](ADR-005-sqlite-control-plane.md) (the password alone made a session, and a session showed every saved password), [ADR-016](ADR-016-terminal-and-logs.md) (point 8 below), [ADR-023](ADR-023-saved-redis-passwords.md) (a reveal asked for no password). New requirements AUTH-008 to AUTH-010.

## Context

One password opens the console, and the console holds the password of every project. Cloudflare Access can stand in front, but not everybody has it, and the owner asked for a second step of Redgres itself. Looking at the sign-in for this showed four more weak places:

- Any program on the server could send the header `CF-Connecting-IP`. Whoever got into a website on the same server could guess with a new address for each attempt, and could write any address into the audit log.
- Attempts were counted for each address alone. One customer has 2^64 addresses in IPv6.
- Somebody who signs in elsewhere ends the session of the owner, because there is one at a time. The owner read "Your session has expired".
- A console left open showed every saved password for up to 24 hours.

## Decision

1. **A code from an app (TOTP, RFC 6238), and the owner chooses.** SHA-1, 30 seconds, six digits, because every authenticator app knows this form. The step before and after count too, and a code opens once. It is about forty lines of our own on Go's `crypto/hmac`, tested with the tables of RFC 4226 and RFC 6238. It is off until the owner turns it on in Settings: the owner password, a QR code with the key for the app, the key as text, one code as proof that the app has it, and then ten recovery codes, which are shown once. No picture is asked of anybody: the server makes the squares with `rsc.io/qr` v0.2.0 (BSD, no dependencies of its own), and the page draws them.
2. **Not over an open way.** Turning on and new recovery codes are refused where the connection is not encrypted, as on port 8989. A key that somebody copied on the way gives every code for ever.
3. **What is stored.** The key of the app is in the control state, encrypted (Fernet, as in the vault). What opens it is in `/var/lib/redgres/secrets/two-step.key` (`0600`), and no backup holds that file. Recovery codes have 80 random bits, and only their SHA-256 is stored. If the file is lost, no code of the app can be checked. The sign-in then stays closed for them, says why, and takes recovery codes.
4. **No numbered migration.** 1.5.1 refuses a control state with a migration it does not know, so the tables are made beside them, like those of the setup link and the API keys. After a rollback to 1.5.1 the sign-in asks for the password alone. The next upgrade brings the second step back, with the same app and codes.
5. **Never locked out for good.** Without the phone a recovery code signs in, once each. Without both, root turns the second step off: `sudo /opt/redgres/current/redgres two-step off`. Whoever is root on the server can read everything there anyway, so this gives nothing away. `create-owner --replace` sets a new password and **keeps** the second step, because a lost password is no lost phone, and says so with the other command. It clears all counted attempts, so that whoever guessed before does not keep the owner waiting.
6. **A new server begins without it.** A restore of everything brings the name, the password and the audit log of the owner. The second step stays behind, as the key file does, and the list of what is left to do names it. The other way would lock out an owner whose old server is gone.
7. **The sign-in asks for the password first,** and for the code only when the password was right. So the page tells somebody with the right password that it is right. Asking for both at once would hide that, but it would tell everybody whether the second step is on, make the owner type a code for a password with a typing mistake, and use codes up. In return, the right password without a good code is an event of its own (`owner.login.code`), also when somebody stops at the code and sends none, and Overview and a message ([ADR-031](ADR-031-messages-when-something-is-wrong.md)) tell the owner that somebody has the password. A slip of the owner just before getting in does not count for that. Between the two steps the server keeps, in memory only, the hash of a random token that the browser has as a cookie for `/api/v1/auth/login` (`HttpOnly`, `SameSite=Strict`). It ends after five minutes, after five wrong codes, with a new password, and with a restart.
8. **Inside the console no code is asked again,** also not for the terminal. Where the owner password is asked today, it stays the only thing. A code would add little there: the session passed both steps. The terminal is no exception, because the check that counts for it happens in the helper of root, against somebody who took over the web process. Such a one gets a fresh code from the owner's next sign-in, and a copy of the key with the helper would be one more place that can lose it. Only what weakens the second step itself, turning it off and new recovery codes, takes the password and a code.
9. **API keys and MCP stay as they are.** A key is random, it has its own rights, and no assistant can type a code. No key reads or changes the second step.
10. **`CF-Connecting-IP` counts only from who may send it.** For a connection from this server Redgres asks the kernel, in `/proc/net/tcp`, under which account the other end runs. The header is believed from the tunnel that Redgres set up, whose unit has an account of its own (`DynamicUser`), from the account that `REDGRES_PROXY_ACCOUNT` names for a proxy of the owner, and from root when the domain was set up by hand, because `cloudflared service install` runs as root. Without the header, attempts of a program on the server count for its account, so that a website that guesses does not lock out the owner who comes through SSH.
11. **The brake counts three things.** For one address and user name, as before: five wrong ones, then a growing wait. An IPv6 address counts as its /64 everywhere. Over all addresses: after 50 wrong passwords in 15 minutes from places where the owner never signed in, further ones from such places wait for a turn, one every two seconds. And wrong codes, over all addresses until a good one: after ten, new places wait a second, then twice as long each time, up to 15 minutes. The last two never hold an address from which the owner signed in during the last 90 days, nor root on the server, who comes through SSH. So a crowd can slow the sign-in from a new place down, and nobody can close it to the owner.
12. **The owner sees it.** Overview has one line with the last sign-in: when, from where, and how many failed since. A browser whose session another sign-in ended gets the time and the address of that one. Only who still has the cookie of the ended session is told, for one day.
13. **Saved passwords ask again after 30 minutes.** A route that shows or renews the password of something that exists needs an owner password that was typed in this session during the last 30 minutes: at the sign-in, or for anything that asks for it. Otherwise it answers `password_needed`, one dialog of the console asks, and the request goes on by itself. The rule is one place in the router, for every route that the catalogue marks. Something new gets a new password that opens nothing of before, so creating asks nothing. We looked at whether this is a nuisance: who signs in to copy one URL never sees it, and a long session asks once per half hour of copying. It does not stop somebody who took over the browser and waits for the password; it stops the one who sits down at an open console.

## Consequences

- The web process reads the key of the app, so whoever takes it over can make codes. The second step is against a stolen password, not against a stolen server.
- The clock of the server must be right to a minute. A refused code brings the time of the server with it, and the page says when the two clocks differ.
- One more dependency, for the picture alone. Without it, the key as text would still work.
- A proxy of the owner, such as nginx, that passed the header on needs `REDGRES_PROXY_ACCOUNT` now. Without it, everybody who comes through it counts as one, which is safe and can make the owner wait.
- A release before 1.6.0 on the same state ignores all of this, also the brake. That is the price of a rollback that works.
- The address in the notice and in the last sign-in is what the audit log already has. It is not kept longer there.

## Alternatives

- **Passkeys (WebAuthn).** Better against a false page, but they are bound to one host name. The console is reached by a domain, through SSH on `127.0.0.1` and before the domain by an address, so a passkey would fail exactly when something is broken. Worth another look later.
- **Codes by e-mail or text message.** Need somebody else's service, and the server sends nothing to anybody today.
- **The key of the app in the vault of PostgreSQL.** Then nobody could sign in while PostgreSQL is down, which is when the console is needed most.
- **The key in a file alone.** Then a restore of the control state would leave the two apart without anybody noticing, and turning it on would be two writes that can end halfway.
- **Several sessions at once.** One at a time is what makes a foreign sign-in visible, so it stays.
- **Blocking an address for hours, or all sign-ins during an attack.** Both let a stranger lock the owner out.
