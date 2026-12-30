# ADR-024: The setup address stays open until the domain works

Status: Accepted
Date: 2026-12-25
Changes: [ADR-012](ADR-012-ui-bootstrap.md) (the limit of 30 minutes), [ADR-013](ADR-013-confirm-reachable-attestation.md) (only the button closes the address), OPS-008

## Context

The setup address, `http://ADDRESS:8989`, is the first way to the console of a new server. It closed for good 30 minutes after the service had started, or when the owner pressed **Close the setup address**.

30 minutes are not enough for a first setup. The owner reads, makes a token at Cloudflare, waits for DNS, gets a coffee. Then the page stops answering in the middle of the work. It cannot say why, because nothing is there any more to say it, and it never comes back. What is left is SSH.

The limit was made against a port that everybody can find. Now the listener itself answers only the address of the owner, also without a firewall, and when the installer does not know that address, nobody gets in. The owner asked why the address should not close only when the domain is there.

## Decision

1. **There is no time limit while the setup address answers only chosen addresses.** Chosen means that `REDGRES_BOOTSTRAP_ALLOW_FROM` is set and every entry in it is a small network: IPv4 `/24` or longer, IPv6 `/64` or longer. A single address counts as one. The setup address then stays open, also after a restart, until the console works over its domain.
2. **When it answers everybody, the 30 minutes stay.** That is the case when the list is empty or one entry is larger than that.
3. **`REDGRES_BOOTSTRAP_TTL` always counts when it is set**, in both cases. It has to be positive, as before. Without it, points 1 and 2 hold.
4. **It closes by itself when the owner signs in over the domain.** That is a successful `POST /api/v1/auth/login` whose `Origin` is exactly `https://` and the console's host name of the stored domain, and which came through the tunnel: from this server itself, with exactly one `CF-Connecting-IP` header. Cloudflare Access has to let people in, as for the button, and the domain must not be on its way out (`disconnect_pending`). Such a sign-in is the proof that the domain works, given by the person who needs it. It ends the older session anyway, so nobody is left working on the setup address. When closing fails, the sign-in still succeeds, the log says what failed, and the button is there.
5. **Close the setup address** on **Domain & Network** stays as it is, as the way by hand.
6. **After closing nothing is new.** The marker `bootstrap.closed`, the rewritten settings and the root helper that removes the firewall rule are the same, and the address never opens again. A server whose setup address has closed under 1.3.0 keeps it closed. When Redgres stops in the middle of closing, the next start finishes it: the settings change first, and the firewall rule and the marker follow. The start knows it by the settings, which are then exactly those of the stored domain. At the close the root helper rewrites `bootstrap.closed` as root (`root:redgres 0640`), so the web process cannot remove it in the state folder to have the port created again ([ADR-038](ADR-038-root-holds-the-ports-of-the-console.md)).
7. **What stays as it was.** Only the address of the owner can open it, and nobody when the installer does not know that address. The setup link works once and for 30 minutes. API keys and the terminal are refused there. pgAdmin and Redis Insight never get such a port.

## What it costs, and why this is acceptable

**The setup address is not encrypted.** Whoever can listen between the browser and the server reads the owner password, the session and every password that a page shows, and can change what is sent. That was true for 30 minutes. Now it is true for as long as somebody uses the address, and without a domain that can be months. Therefore the console says so on that address and leads to **Domain & Network**.

**One address is not always one person.** Everybody behind the same internet connection has it: an office, a household, sometimes many customers of a mobile network. A provider can also give it to somebody else later. These people see the sign-in page. They do not get in without the owner password, and after five wrong ones the sign-in is locked for their address, up to 15 minutes at a time. That locks out the owner there, too, but not through SSH. Before there is an account, they need the setup link.

For everybody else nothing has changed: a scan of the internet gets no page on this port, however long it is open.

## Consequences

- A setup can take days, with restarts in between.
- When the internet address of the owner changes, port 8989 no longer answers them. `ssh -L 8790:127.0.0.1:8790 root@SERVER` always works. The new address can also be put into the settings.
- An owner who never sets up a domain keeps the port open for the one address. [DOMAIN_AND_NETWORK.md](../DOMAIN_AND_NETWORK.md#the-setup-address) says how to close it without one.
- Behind a proxy other than a Cloudflare Tunnel there is no `CF-Connecting-IP`, so the address does not close by itself. The button closes it.
- Whoever signed in on the setup address changes the password once the domain works ([ADR-016](ADR-016-terminal-and-logs.md)).
- When the time limit closed the address before there was a domain, the settings do not know that domain. The session cookie of a browser that came with `https` is `Secure` all the same.
- After a rollback to 1.3.0 the program of 1.3.0 decides again: 30 minutes after its start the address closes for good.

## Alternatives

- **Open to everybody until the domain is there**, as other panels do. It would not matter that an address changes. But then the whole internet can try passwords, and one mistake in the sign-in is enough to lose the server.
- **A limit of a day.** The same surprise, one day later. And whoever can do harm from the owner's own address does not need more than a day.
- **A check from the server itself whether the domain works.** ADR-013 still holds: Access stands in front of the page, the server may resolve the name differently, and an answer to the server does not prove that the owner gets in. Closing on such a check could lock the owner out.
- **A certificate for the IP address.** It would end the missing encryption. Let's Encrypt issues them for [160 hours](https://letsencrypt.org/2026/01/15/6day-and-ip-general-availability), and checks the address [only with `http-01` or `tls-alpn-01`](https://letsencrypt.org/2025/07/01/issuing-our-first-ip-address-certificate), over port 80 or 443. So one of these ports would have to be open to the whole internet at every renewal, every few days, on a server that may use both for something else.
