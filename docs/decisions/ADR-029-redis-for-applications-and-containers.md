# ADR-029: Redis users for real applications, and Redis for containers

Status: Accepted
Date: 2026-12-28
Changes: [ADR-006](ADR-006-redis-command-allowlist.md) (what is on the allow-list), [ADR-003](ADR-003-network-boundaries.md) (Redis also answers on a Docker network of this server). Changed requirements REDIS-004, REDIS-005, REDIS-006 and REDIS-007, new REDIS-012, REDIS-013 and REDIS-014.

## Context

Until 1.5.1 no Redis user that Redgres made could run a script, a transaction, `PUBLISH`, `SUBSCRIBE`, `INFO`, `SELECT` or `CLIENT SETNAME`, not even with every command of Custom ticked. So BullMQ, Laravel queues, Celery, Socket.IO, the object cache of WordPress and most locks failed with `NOPERM`, and the owner saw that only in the log of the application. Rules that somebody then added by hand went away without a word at the next change in the console.

Containers on the same server could not reach Redis at all: it listens on `127.0.0.1:6380`, and in a container that is the container itself. The documentation told people to give up the network of the container with `--network host`.

## Decision

1. **A preset `app`, "App with cache and jobs".** It is the first choice when a user is made, and it is the whole allow-list. The libraries send so many commands, some only from their scripts and only in rare moments such as a second try of a job, that a shorter list would fail one of them at night. The other presets stay as they were. `cache-read-write` stays the default of the API, so that a program that names no preset gets what it always got.
2. **One prefix holds everything.** Redis itself checks every command that names a key or a channel against the rules `~shop:*` and `&shop:*`, also each call inside a script, also when the script did not declare the key. A refused command is refused inside a script as well. We verified this on 8.2, 8.8 and 8.12, and the integration tests do it again for each series. A user without a command for channels gets no channel.
3. **What the list holds**, in groups that Custom shows with a sentence each: connection, figures of Redis (`INFO`, `TIME`), keys, values, flags and estimates, hashes, lists, sets, sorted sets, streams, transactions, scripts, messages. Commands with parts are listed by part: `client|setname`, `script|load`, `pubsub|numsub`. Every name exists in every supported series, because Redis refuses the whole user when it does not know one of them.
4. **What stays refused, and why:**
   - `FLUSHALL`, `FLUSHDB`, `SWAPDB`: they hit everybody's keys. Redgres can delete the keys of one user instead (point 8).
   - `KEYS`: it stops Redis for everybody while it looks through all names. `SCAN` does the same in steps and is on the list.
   - `CONFIG`, `ACL`, `DEBUG`, `MODULE`, `SHUTDOWN`, `REPLICAOF`, `MIGRATE`, `CLUSTER`, `SAVE`: they are for whoever runs the server.
   - `MONITOR`, `CLIENT LIST`, `CLIENT KILL`, `CLIENT PAUSE`, `CLIENT TRACKING`, `PUBSUB CHANNELS`, `SLOWLOG`, `LATENCY`: they show or stop what others do.
   - `FUNCTION`, `FCALL`, `SCRIPT FLUSH`, `SCRIPT KILL`: libraries and the cache of scripts belong to all users together.
   - `SORT`: with `BY` and `GET` it reads keys that a rule cannot see. `MOVE`, `RANDOMKEY`, `DBSIZE`, `OBJECT`, `DUMP`, `RESTORE`, `WAIT`, `COMMAND` and the commands of modules: no library of our list needs them.
5. **`SELECT` is allowed with every number.** The rules of Redis cannot tell the numbers apart, clients send `SELECT 0` at the start, and Laravel keeps its cache in database 1. It opens nothing: the prefix holds in every database.
6. **What an application with this preset can still see or do to others.** `SCAN` shows the names of all keys, not their values. All presets with `SCAN` always did. `INFO` shows figures of the whole Redis and no secret. A script that never ends stops Redis for everybody, until somebody with full rights runs `SCRIPT KILL`; the documentation has the command. Projects that must not know of each other at all need a Redis of their own.
7. **Patterns of messages are compared letter by letter.** Redis lets a user `PSUBSCRIBE` only to a pattern that stands in its rules as it is. So the rules also name the patterns of the libraries we know, each below the prefix: the older adapter of Socket.IO for its main namespace, and the remote control and the events of Celery. They give nothing that `&shop:*` does not. A pattern with a name in it that only the application knows cannot stand there: other namespaces of that adapter (`shop:socket.io#/admin#*`), and the events `active`, `waiting`, `stalled`, `duplicated` and `debounced` of Bull 4 (`shop:bull:mails:active*`). The page says then that the pattern is missing in the rules, and not that the prefix is; the documentation names the sharded adapter and BullMQ, which use no pattern.
8. **The owner sees what Redis refused, and what the keys take.**
   - The page of a user shows from `ACL LOG` which command, key or channel was refused, how often and when, and one step allows a command that is on the list. Of a key it shows the name up to the first colon, 40 letters at most, because the rest can be a session token, and never a value. `CLIENT SETINFO` is left out: libraries tell Redis their name with it and go on when it is refused, so it is never the reason that an application fails.
     A name of many megabytes makes `ACL LOG` larger than what Redgres takes in for one answer. The page then says so, with the command that empties the list.
   - It counts the keys below the prefix in all databases, for two seconds at most, and reckons their memory from a sample.
   - It can delete all of them. This needs the switch **Delete Redis keys** (ADR-015), the typed prefix and the owner password, goes with `UNLINK` in steps of 500 for one minute at most, says when some are left, and is audited before it begins and at its end, with the number and without a name. An API key needs `redis.destructive` for it.
9. **Nothing that somebody added by hand goes away in silence.** Redgres names every rule that it would not have made. A change of the permissions is refused until the request names those rules as well, and the console asks for that with a tick.
10. **Disable ends the open connections, Rotate offers it.** Redis checks a password only when a connection begins. So a user that is switched off went on working until its program closed the connection. Now `CLIENT KILL USER` follows `Disable` always, and `Rotate` when the owner ticks it. When Redis does not do it, the change stands and the answer says so.
11. **Existing users keep what they have.** Neither an update nor a start changes a rule. **Edit permissions** gives them more and leaves the password.
12. **A Docker network `redgres` for containers of this server.** Redis answers there as `redgres-redis:6379`. The owner joins a container to it, by its Compose file or with `docker network connect redgres NAME`.
    - The network is internal. It gives no way to the internet, and joining it changes neither the default route of Redis nor its port on the loopback nor a connection that is open. That is why an update can join a Redis that runs, without a restart. A container that joins needs its own network besides, for everything else.
    - The name is `redgres-redis`, and not `redis`, because many Compose files have a service of that name. Docker answers `redis` with the one of the application first.
    - The compose file names the network, so a new container of Redis is in it again after a patch, a repair or a restore. When a network `redgres` exists that somebody else made, Redgres does not touch it, does not join it, and says so. The label of Compose tells them apart.
    - **Whoever is on the network also reaches the other containers on it.** Containers of one network of Docker reach each other on every port. And because Redis speaks without TLS there, one that was broken into can put itself between another one and Redis and read its password; we tried that, and it works with the rights that Docker gives every container. Docker can forbid containers of a network to talk to each other (`enable_icc=false`), but then none of them reaches Redis either. So the network `redgres` is for containers that may trust each other. The page of a user and the documentation show first how each website gets a network of its own, named after its user, made with `docker network create --internal --subnet RANGE shop-redis` and `docker network connect shop-redis redgres-redis`. The page fills in the range, because Docker itself has ranges for 31 networks only and each project of Compose takes one. Redis has the same name in all of them, and a container on one reaches nobody on another. The root job puts Redis back into these networks when it makes the container again, and so does `redis-acl-persist`. A container that is made again by hand is not in them.
    - To Redis itself whoever is on the network can do what a program on the server can: try to sign in. That is not new in itself: Docker lets every container reach a port that is published on the loopback by the address of the container behind it, so any container could try to sign in to Redis before, too, when it knew that address. Before Redis joins, the installer checks that no user that is on works without a password; otherwise it does not join.
    - The setting `REDGRES_REDIS_CONTAINER_ADDRESS` tells the console the address. The root side writes it when Redis is on the network and takes it away when it is not. Without it the console shows the one address as before.
    - No firewall rule is needed: containers of one network talk over their bridge.
    - The uninstaller names the containers of the owner that are still on the network, takes them off it and removes the network. They go on without it.
13. **The user `default` stays on, with its password.** The console, the backups, the root job and the installer sign in with it, and a rollback to 1.5.1 needs it. Its password has 192 random bits and stands in files that only root and Redgres can read. Turning it off would need an administrator of our own in Redis on every server, before anything else could change; that is a decision of its own.
14. **Libraries without a prefix.** Sidekiq has had none since version 7, so it does not work with a user that has one. We say so, and do not offer a user for all keys: that would open the keys of every other project to it. Such a program gets a Redis of its own.

## How each library is given its prefix

Tried with the real library against a user of the preset `app` on 8.2.13. Those of the last section run in a job of `ci.yml`.

| Library | Setting for the prefix `shop` |
|---|---|
| BullMQ | `prefix: "shop:bull"` for every `Queue`, `Worker` and `QueueEvents`. Not `keyPrefix` of ioredis, which BullMQ refuses. `getWorkers()` needs `CLIENT LIST` and is refused |
| Bull 4 | `prefix: "shop:bull"`. Its events `waiting`, `duplicated` and `debounced`, and with `global:` also `active` and `stalled`, need a pattern and are refused (point 7) |
| ioredis | `keyPrefix: "shop:"`. It does not reach the channels of `publish` and `subscribe` |
| Socket.IO, `@socket.io/redis-adapter` | `key: "shop:socket.io"`, for the main namespace only (point 7); the sharded adapter, for every namespace: `channelPrefix: "shop:socket.io"`; `@socket.io/redis-streams-adapter`: `streamName: "shop:socket.io"`, `sessionKeyPrefix: "shop:socket.io:session:"` and `channelPrefix: "shop:socket.io"` |
| Celery | `global_keyprefix: "shop:"` in `broker_transport_options` and in `result_backend_transport_options` |
| RQ | None. Its keys begin with `rq:`, so its user gets the prefix `rq` |
| django-redis | `KEY_PREFIX: "shop"`. `cache.clear()` needs `FLUSHDB` and is refused; `delete_pattern` works. `cache.keys()` needs `KEYS` and is refused; `iter_keys()` works |
| channels_redis | `prefix: "shop:asgi"` |
| Dramatiq | `namespace="shop:dramatiq"` |
| Laravel | `REDIS_PREFIX=shop:`, with Horizon also `HORIZON_PREFIX=shop:horizon:`. `cache:clear` on the store `redis` sends `FLUSHDB` and is refused |
| WordPress, Redis Object Cache | `WP_REDIS_PREFIX` `shop:` and `WP_REDIS_SELECTIVE_FLUSH` `true`, with `WP_REDIS_HOST`, `_PORT`, `_USERNAME` and `_PASSWORD`. Turned on with its button: `wp redis enable` sends `FLUSHDB` first and gives up when that is refused, and the button goes on without it. So the entries from before stay, and **Flush Cache**, which keeps to the prefix, takes them away |
| Rails | `namespace: "shop"` for the cache store, with fragments, `rate_limit` and sessions in it. Action Cable does not fit: from 7.2 to 8.1 it subscribes to the fixed channel `_action_cable_internal` whatever `channel_prefix` says, Redis refuses that, and the thread that listens ends the program. Solid Cable and its adapter for PostgreSQL work without Redis; the second one listens on the connection of `database.yml`, which has to be the direct one |
| Sidekiq | None since version 7: it does not fit |

## Consequences

- An application moves to Redgres without a change of its code when its library has a setting for the prefix.
- A command that a library starts to send in a new version is refused until a release of Redgres brings it. The owner sees it on the page of the user, with what is refused for good.
- A new entry of the list needs a line here, a look at what the command reaches beyond the prefix, and the live tests for each series.
- Redis has a second way in. It needs a container on the same server that somebody with the rights of root joined, and a password.
- Docker has address ranges for about 30 networks. With many websites, each with a network of its own for Redis, the owner gives them small ranges by hand (`--subnet`).
- A rollback to 1.5.1 leaves the users, the network and the setting as they are. 1.5.1 shows a user of the preset `app` as Custom with limited rules, and it ignores the setting. Its **Edit permissions** would write the shorter list of 1.5.1 again.
- Where Redgres runs alone with an administrator of Redis that has fewer rights, that user needs `+acl|log` and `+client|kill` for points 8 and 10. Without them the console says what is missing and does the rest. Since 1.6.3 also `+acl|users` and `+acl|getuser`: with them the console reads one user or one page of users, and without them it reads the rules of everybody each time, as before.

## Alternatives

- **A command list for each library.** More choices for the owner, each of them wrong after the next version of the library.
- **Redis on the bridge of Docker, or on all addresses with a firewall rule.** Every container of the server would reach it, and a wrong rule opens it to the internet.
- **A network for each user of Redis, made by Redgres.** It would keep websites apart without a thought of the owner. The web process has no rights in Docker, so it needs a root job that takes orders for networks, and a way to say which container belongs to which user. That is work for a later version.
- **`host.docker.internal` or `network_mode: host`.** The first needs Redis on a second address, the second takes the isolation of the container away.
- **An own Redis for each project.** It isolates fully and costs memory, updates and backups for each. Redgres manages one Redis (ADR-002).

## Addition of 30 December 2026: the libraries run

Until then the integration tests sent the commands that the libraries were known to send. Now `scripts/redis-libraries-check.sh`, a step of the job `containers` of `servers.yml`, builds a small program with each real library and lets it work as a user that Redgres made, with the preset `app` and the setting from the table, against 8.2.13, 8.8.6 and 8.12.2:

| Program | What it does |
|---|---|
| BullMQ 6.9.8 with ioredis 6.2.0 | jobs with a delay, a repetition, a second try, priorities and a limit, a flow, events, and taking all of it away |
| Celery 5.7.0, django-redis 7.0.0 with Django 6.1.4 | results, a chord, a second try, a countdown, revoking and the remote control; the cache with locks, counters, expiry and deletion by pattern |
| Laravel 13.50.0 with phpredis 6.4.0 and Horizon 5.52.0 | cache, tags, locks, limits, transactions, a queue with a second try and a delay, Horizon |
| Rails 8.1.4.1 with redis 6.1.1 | pages with parts from the cache, sessions, a limit of requests, counters, deletion by pattern |
| Sidekiq 8.1.8 | that it still does not fit |
| WordPress 7.2.0 with Redis Object Cache 3.1.2 | the plug-in turned on, off and emptied on its page, a website with posts, transients, groups |

Afterwards the test reads what Redis refused each of them, and compares it with this document: `FLUSHDB`, `KEYS`, `CLIENT LIST` and the channel of Action Cable, as the table says, and nothing else. No preset needed a new command. The test fails in both directions, so also when a new version of a library no longer needs what we warn about.

The other presets have no library of their own. `TestLiveRedisPresetsWork` does the work each of them is for, with blocking commands and with `SCAN` over some hundred keys, and checks what each one refuses.
