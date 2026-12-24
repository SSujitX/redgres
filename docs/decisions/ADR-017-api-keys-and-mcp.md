# ADR-017: API keys and an MCP server

Status: Accepted
Date: 2026-12-23

## Context

The owner wants scripts and any AI assistant to do what the console does: a documented HTTP API and a server for the Model Context Protocol (MCP), as in their project Docklift. It must hold up on a public server.

Until now the API had one caller: the console, with a session cookie and a CSRF token. A key is different. It lies in a file on another machine, it works while the owner sleeps, and an AI that holds it reads text that strangers wrote: rows, key names, log lines. Such text can try to give it orders.

## Decision

1. **One API, two ways to sign in.** There is no second API. A key opens the routes under `/api/v1` that the console uses, and every check of a route stays: validation, protected databases and users, change switches, typed names, comparison with old values, the backup gate of Drop, audit.
2. **Closed by default.** A route accepts a key only where the code says so. A new route is for the console alone until someone decides otherwise. A test walks all routes and compares them with the catalogue of point 9.
3. **A key can do what the owner ticked.** It carries a list of capabilities, always with `platform.read`. The dialog starts with reading only. The list cannot be changed later; a key is replaced, not widened.
4. **What no key can do**, whatever is ticked: open the terminal, manage keys, change the owner password, sign in or out, turn change switches on or off, connect or disconnect the domain, open pgAdmin or Redis Insight or show their password. Each of these would let a key give itself more rights, or cut the owner off.
5. **The owner password is asked for when a key is made**, not at each call. Where a route wants `owner_password`, a key with the right capability goes without it, and a request with a key **and** that password is refused, so that nobody puts the owner password into the settings of an assistant. The change switches in Settings still have to be on.
6. **The key.** `rgk_` and 43 characters from 32 random bytes. It is shown once. Redgres stores its SHA-256, its first 12 characters, name, capabilities, and times. An expiry is required: 1 to 365 days, 90 by default. At most 50 keys. Changing or resetting the owner password deletes all of them.
7. **Only in the `Authorization` header.** Never in an address, a cookie or a body. A request with a key ignores the session cookie and needs no CSRF token, because no browser sends that header by itself. A request that carries an `Origin` other than the console's is refused, so no web page can use a key.
8. **Only over an encrypted way**, by the rule of the terminal (ADR-016): the HTTPS address of the console, or loopback, which is the server itself or an SSH port forward. The first-run address on port 8989 refuses keys. Cloudflare Access stays in front of everything. A client gets through it with a service token of Cloudflare, sent in two more headers; Redgres shows the steps and never opens a hole in Access.
9. **One catalogue.** A table in the code describes every route: what it does, its parameters, the capability, whether it reads, adds, changes or destroys, whether it returns a password, and the reason when it is for the console alone. The OpenAPI document, the MCP tools and the reference in the console are made from it, so they cannot disagree.
10. **MCP at `/mcp`**, Streamable HTTP, without state. Each action is a tool of its own with the hints *reads only* or *destroys*, so that a client can ask before the dangerous ones. There is no tool that calls any address: it would hide a deletion behind a harmless name. A key sees only the tools it may use. A tool call goes through the router inside the process with the same key and client address, so it meets the same checks as over HTTP.
11. **Limits.** Wrong keys are counted per client address and slowed down after 20 in 15 minutes; a valid key from that address still works. One key gets 240 requests a minute and 8 at a time. Answers through MCP are at most 256 KB.
12. **Audit.** Making and deleting a key, its first use, its use from another address (at most 20 a day, one IPv6 network of 64 bits counts as one), its use from more addresses than that (one event, `apikey.many_addresses`) and refusals are events. Everything a key does carries its name as the actor, `key NAME`.
13. **Storage.** A key is tied to the owner password it was made under, by a hash of the stored password hash. So a release that knows no keys, or a restored state file, cannot leave a key alive after the password changed. The table `api_keys` is made outside the numbered migrations, like the change switches (ADR-015), so that a rollback to an older release still opens the state file. That release knows no keys and refuses them.
14. **Dependency.** The official Go SDK of the protocol, `github.com/modelcontextprotocol/go-sdk`, 1.9.1, pinned, with `github.com/google/jsonschema-go` 0.4.3 for the schemas. The protocol has five revisions in use and changes about twice a year; an implementation of our own would be wrong for some client. Only its server side is used; no client, no OAuth.

## Consequences

- Whoever has a key can do what it allows until it expires or is deleted, through Access or from the server. That is why reading is the default and passwords, changes and deletions are ticked one by one.
- What a key reads goes to the company that runs the assistant: rows, key values, log lines. A key that may show passwords, or make databases or Redis users, hands passwords to it. The dialog says so.
- A password opens the data itself. Whoever holds a key with *Create and set up* or *Show and renew passwords* can connect to PostgreSQL or Redis with the password it got, and there neither the other capabilities nor the change switches count. For Redis this reaches every project, because a user can be made for any key prefix. Redgres does not try to hide this behind a check of overlapping prefixes: a key that may read, but not change, could still make a user that changes. The dialog and the documentation say it.
- Redgres cannot protect an assistant from text in the data that tries to steer it. It marks such text as data, leaves dangerous tools out of a key that did not get them, and keeps the change switches as a second lock that no key can turn.
- Restoring an older state file brings back keys that were deleted after it was saved. The restore guide says to look through the list.
- An assistant that can only sign in with OAuth, such as a web chat, cannot connect.
