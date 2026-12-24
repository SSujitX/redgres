import { Cmd, DocLink, Example, H2, Lead, Term, Terms, Ui } from "../articleParts";

export function RedisKeys() {
  return (
    <>
      <Lead>
        The Keys page shows what your applications store in Redis. Names are grouped at their colons, so{" "}
        <code>storefront:session:81</code> stands under <code>storefront:</code> and then <code>session:</code>.
      </Lead>
      <H2>Find a key</H2>
      <p>
        Open a group, or type a part of the name into <Ui>Search keys</Ui>. You can limit the list to one type. In a large
        Redis a search looks through a part of the keys at a time; <Ui>Load more</Ui> or <Ui>Keep searching</Ui> goes on
        from there. The numbers of the groups are then an estimate, and the page says so.
      </p>
      <H2>Change a value</H2>
      <ol>
        <li>Open the key. You see everything in it.</li>
        <li>Double-click a value, or select it and type. The change waits.</li>
        <li>
          Choose <Ui>Review and save</Ui>, compare old and new, and enter your Redgres password.
        </li>
      </ol>
      <p>
        If an application changed the same value in the meantime, nothing is saved. The time when the key expires stays
        as it is.
      </p>
      <Terms>
        <Term name="Add field or member">For hashes, sets and sorted sets.</Term>
        <Term name="Remove">Tick fields, members or stream entries. The review lists them before anything happens.</Term>
        <Term name="Change expiry">Sets when Redis removes the key by itself, or that it never does.</Term>
        <Term name="Delete key">Removes the key at once. To delete several, tick them in the list.</Term>
      </Terms>
      <p>
        Changes start turned off. The first time you try, Redgres asks for your password to turn them on. The switches{" "}
        <Ui>Change Redis values</Ui> and <Ui>Delete Redis keys</Ui> stand in <Ui>Settings</Ui>.
      </p>
      <H2>What cannot be changed here</H2>
      <ul>
        <li>Values that are not plain text can be read but not changed.</li>
        <li>A text is shown up to 256 KB and can be changed up to 28 KB.</li>
        <li>One save holds at most 100 changes.</li>
        <li>Items cannot be added to a list or removed from it.</li>
        <li>New keys come from your applications, not from this page.</li>
      </ul>
      <p>
        For anything else use Redis Insight, see <DocLink to="expert-tools" />.
      </p>
      <H2>If keys disappear</H2>
      <p>
        A key goes away when its time is over or when an application deletes it. Redis itself deletes keys only when its
        memory is full and it may do that. Redgres 1.3.0 and older allowed it on servers with less than about 2 GB of
        memory: Redis has 64 MB there, and then deletes the keys that were not used for the longest time. These commands
        show whether that happens.
      </p>
      <Cmd id="redis-evicted" />
      <Cmd id="redis-memory" />
      <H2>If Redis is full</H2>
      <p>
        A new installation gives Redis a quarter of the memory of the server, or an eighth below about 2 GB. When that is
        full, Redis refuses to store more and deletes nothing. Overview warns from 90% on. This raises the limit:
      </p>
      <Cmd id="redis-memory-limit" />
      <H2>If a change is refused</H2>
      <p>
        “Redis refused the change. Nothing was saved.” often means that Redis cannot write to its disk or has no memory.
        Look at its log.
      </p>
      <Cmd id="logs-redis" />
    </>
  );
}

export function RedisAclUsers() {
  return (
    <>
      <Lead>
        An ACL user is a Redis login with its own password, its own keys and its own list of commands. Give each
        application one, so that a leaked password opens only that application&apos;s keys.
      </Lead>
      <H2>Create a user</H2>
      <ol>
        <li>
          On <Ui>ACL users</Ui> choose <Ui>Create ACL user</Ui>.
        </li>
        <li>
          Enter a user name of 3 to 48 characters: small letters, numbers, <code>-</code> and <code>_</code>.
        </li>
        <li>
          Check the key prefix. With the prefix <code>shop</code> the user can reach only keys that start with{" "}
          <code>shop:</code>. Your application has to begin every key with it.
        </li>
        <li>Choose a permission preset.</li>
        <li>
          Copy the password from the ticket, then choose <Ui>I have copied it</Ui>. It is shown only this once.
        </li>
      </ol>
      <H2>Which preset?</H2>
      <Terms>
        <Term name="Cache read/write">For caches and sessions: read, write, delete, set the expiry.</Term>
        <Term name="Read only">For something that only looks, such as a report.</Term>
        <Term name="Queue/worker">
          For jobs. Choose the kind your queue library uses: <Ui>Lists</Ui>, <Ui>Streams</Ui> or <Ui>Sorted sets</Ui>.
        </Term>
        <Term name="Custom">
          You tick the commands yourself. The list holds only commands that were tested with Redgres.
        </Term>
      </Terms>
      <p>
        <Ui>Permission presets</Ui> shows the exact commands of each. Some libraries need more than a preset holds, for
        example Lua scripts. Then Redis answers NOPERM and names the command. Take <Ui>Custom</Ui> and add it if it is in
        the list.
      </p>
      <H2>Change a user</H2>
      <Terms>
        <Term name="Edit permissions">Changes the key prefix and the commands. The password stays the same.</Term>
        <Term name="Rotate">Makes a new password and shows it once. The old one stops working immediately.</Term>
        <Term name="Disable">Blocks new sign-ins until you enable the user again. Open connections stay.</Term>
        <Term name="Delete">
          Removes the user and ends its connections. Its keys stay. You type the user name and your Redgres password to
          confirm.
        </Term>
        <Term name="Show these keys">Opens the Keys page at the prefix of the user.</Term>
      </Terms>
      <H2>Protected and limited users</H2>
      <p>
        <Ui>Protected</Ui> users, such as <code>default</code>, can be looked at but not changed here. Redgres itself
        signs in as <code>default</code>. <Ui>Limited</Ui> means that a user has rules Redgres cannot show exactly, so
        what you see may be incomplete.
      </p>
      <H2>If a user is refused</H2>
      <Terms>
        <Term name="WRONGPASS">The user name or the password is wrong, or the user is disabled.</Term>
        <Term name="NOAUTH">The application did not sign in at all. Its settings lack the user or the password.</Term>
        <Term name="NOPERM">The user may not run this command, or the key does not start with its prefix.</Term>
      </Terms>
      <Cmd id="redis-denied" />
    </>
  );
}

export function RedisConnect() {
  return (
    <>
      <Lead>
        Redis answers on this server only, on port 6380. An application needs a Redis ACL user with its password, and has
        to begin its keys with the prefix of that user. The ticket of a new user shows the whole URL, once.
      </Lead>
      <H2>What is reachable from where</H2>
      <Terms>
        <Term name="On this server">
          Host <code>127.0.0.1</code>, port <code>6380</code>. The usual Redis port 6379 is not used.
        </Term>
        <Term name="In a container on this server">
          In a container, <code>127.0.0.1</code> is the container itself. Start it with <code>--network host</code>, or
          with <code>network_mode: host</code> in a Compose file.
        </Term>
        <Term name="On another machine">
          Not directly, also not with a domain. The name <code>rs</code> of your domain is kept for a later version. Use an
          SSH tunnel.
        </Term>
      </Terms>
      <p>
        The connection is not encrypted. That is safe while it stays on this server or inside an SSH tunnel. Never open
        port 6380 to the internet.
      </p>
      <H2>From another machine</H2>
      <Example title="On the other machine">ssh -N -L 6380:127.0.0.1:6380 root@SERVER</Example>
      <p>
        SERVER is the address of this server. While the command runs, use <code>127.0.0.1</code> and port{" "}
        <code>6380</code> on that machine. Every request travels through the tunnel, so a cache is slower than on the same
        server.
      </p>
      <H2>Examples</H2>
      <p>
        Replace ACL_USER, and begin the keys with your own prefix. The password comes from the environment variable{" "}
        <code>REDIS_PASSWORD</code>.
      </p>
      <Example title="As a URL">redis://ACL_USER:PASSWORD@127.0.0.1:6380</Example>
      <Example title="Node.js with redis">
        {`import { createClient } from "redis";

const client = createClient({
  username: "ACL_USER",
  password: process.env.REDIS_PASSWORD,
  socket: { host: "127.0.0.1", port: 6380 },
});
client.on("error", console.error);

await client.connect();
await client.set("shop:hello", "world", { EX: 60 });`}
      </Example>
      <Example title="Node.js with ioredis">
        {`import Redis from "ioredis";

const redis = new Redis({
  host: "127.0.0.1",
  port: 6380,
  username: "ACL_USER",
  password: process.env.REDIS_PASSWORD,
  keyPrefix: "shop:",
});`}
      </Example>
      <Example title="Python with redis">
        {`import os
import redis

r = redis.Redis(
    host="127.0.0.1",
    port=6380,
    username="ACL_USER",
    password=os.environ["REDIS_PASSWORD"],
    decode_responses=True,
)
r.set("shop:hello", "world", ex=60)`}
      </Example>
      <Example title="Go with go-redis">
        {`rdb := redis.NewClient(&redis.Options{
	Addr:     "127.0.0.1:6380",
	Username: "ACL_USER",
	Password: os.Getenv("REDIS_PASSWORD"),
})
err := rdb.Set(ctx, "shop:hello", "world", time.Minute).Err()`}
      </Example>
      <Example title="PHP with phpredis">
        {`$redis = new Redis();
$redis->connect('127.0.0.1', 6380);
$redis->auth(['ACL_USER', getenv('REDIS_PASSWORD')]);
$redis->set('shop:hello', 'world', 60);`}
      </Example>
      <H2>If it does not connect</H2>
      <Terms>
        <Term name="Connection refused">
          Wrong port, inside a container without the network of the host, or Redis is down.
        </Term>
        <Term name="WRONGPASS, NOAUTH or NOPERM">
          Redis answered but refused. See{" "}
          <DocLink to="redis-acl-users" at="If a user is refused">
            If a user is refused
          </DocLink>
          .
        </Term>
      </Terms>
      <Cmd id="redis-status" />
      <Cmd id="redis-ping" />
    </>
  );
}

export function RedisRestart() {
  return (
    <>
      <Lead>
        Redis works in memory and writes every change to a file as well. After a restart it reads the file, so keys and
        users are still there. This article says what can get lost.
      </Lead>
      <H2>What stays</H2>
      <Terms>
        <Term name="Keys">
          Redis writes to its log file about once a second. If the server loses power, the last second can be missing. A
          normal restart loses nothing.
        </Term>
        <Term name="Expiry times">They go on. A key whose time ran out during the restart is gone.</Term>
        <Term name="ACL users">They stand in a file next to the data. A new installation has this file.</Term>
      </Terms>
      <H2>What does not stay</H2>
      <ul>
        <li>Open connections. Most libraries connect again by themselves.</li>
        <li>Messages of publish and subscribe. Who was not connected does not get them.</li>
        <li>Keys Redis removed because its memory was full.</li>
        <li>
          Settings somebody changed with <code>CONFIG SET</code>. Only <code>/etc/redgres/redis.conf</code> counts.
        </li>
      </ul>
      <H2>If Redis has no ACL file</H2>
      <p>
        On a server installed with an old version, a change to a user shows: “Redis has no ACL file, so this change is
        lost when Redis restarts.” Run this once, in a quiet moment. It checks every user before and after, and puts
        everything back if something fails.
      </p>
      <Cmd id="redis-acl-persist" />
      <H2>Check it yourself</H2>
      <Cmd id="redis-persistence" />
      <Cmd id="redis-key-count" />
      <Cmd id="redis-restart" />
      <p>Run the second command again afterwards. The number of keys is the same, less those that expired.</p>
      <H2>Keep nothing only in Redis</H2>
      <p>
        The nightly backup holds Redis as well, but it is up to a day old. Keep what you cannot lose in PostgreSQL. See{" "}
        <DocLink to="restore" at="Restore Redis">
          Restore Redis
        </DocLink>{" "}
        for the way back.
      </p>
    </>
  );
}
