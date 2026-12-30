import { composeLines } from "../../redis/containers";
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
        Open a group, or type a part of the name into <Ui>Search keys</Ui>. You can limit the list to one type. In a
        large Redis a search looks through a part of the keys at a time; <Ui>Load more</Ui> or <Ui>Keep searching</Ui>{" "}
        goes on from there. The numbers of the groups are then an estimate, and the page says so.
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
        <Term name="Remove">
          Tick fields, members or stream entries. The review lists them before anything happens.
        </Term>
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
        A new installation gives Redis a quarter of the memory of the server, or an eighth below about 2 GB. When that
        is full, Redis refuses to store more and deletes nothing. Overview warns from 90% on. This raises the limit:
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
          <code>shop:</code>. Your application has to begin every key with it, see{" "}
          <DocLink to="redis-connect" at="Set the prefix">
            Set the prefix
          </DocLink>
          .
        </li>
        <li>
          Choose a permission preset. <Ui>App with cache and jobs</Ui> is right for most applications.
        </li>
        <li>
          Copy the URL from the ticket into the settings of your application, then choose <Ui>Done</Ui>. The password is
          saved in the encrypted vault, so you can see it again.
        </li>
      </ol>
      <p>
        The vault is in PostgreSQL. Where Redgres has no PostgreSQL, or cannot reach it, the ticket says that the
        password is shown once. Then copy it before you close the ticket.
      </p>
      <H2>Open and connect</H2>
      <p>
        Choose a user in the list. Its <Ui>URL</Ui> stands below the name. It shows stars in place of the password, and{" "}
        <Ui>Copy</Ui> puts in the real one. There is one URL for programs on this server and one for containers.{" "}
        <DocLink to="redis-connect" /> goes through every step, also for an application on another machine.
      </p>
      <p>
        If the page says that Redgres has no password for this user that works, the user was made with Redgres 1.3.0 or
        older, or somebody changed its password outside Redgres. <Ui>Rotate</Ui> makes a new one and saves it. The old
        one stops working then, so put the new URL into your application at once.
      </p>
      <H2>Which preset?</H2>
      <Terms>
        <Term name="App with cache and jobs">
          For a real application, and the one to take when you are not sure. Cache, sessions, background jobs, live
          messages, locks and scripts work, for example with BullMQ, Laravel, Celery and Socket.IO. All of it stays
          below the prefix.
        </Term>
        <Term name="Cache read/write">
          For simple caches and sessions: read, write, delete, set the expiry. No job libraries, no scripts and no
          messages.
        </Term>
        <Term name="Read only">For something that only looks, such as a report.</Term>
        <Term name="Queue/worker">
          For a worker you wrote yourself with plain commands of Redis. Choose what it uses: <Ui>Lists</Ui>,{" "}
          <Ui>Streams</Ui> or <Ui>Sorted sets</Ui>. A job library needs <Ui>App with cache and jobs</Ui>.
        </Term>
        <Term name="Custom">
          You tick whole groups, such as Hashes or Scripts, or single commands in them. The list holds only commands
          that were tested with Redgres.
        </Term>
      </Terms>
      <p>
        <Ui>Permission presets</Ui> shows the exact commands of each. Some commands stay closed to every application:
        those that hit the keys of others, such as <code>FLUSHALL</code> and <code>KEYS</code>, and those for whoever
        runs the server, such as <code>CONFIG</code>.
      </p>
      <p>
        A user reads and writes only below its prefix. With <code>SCAN</code>, which every preset but{" "}
        <Ui>Queue/worker</Ui> holds, it can still see the names of all keys, though not what is in them. So put no
        secret into the name of a key.
      </p>
      <H2>Change a user</H2>
      <Terms>
        <Term name="Edit permissions">
          Changes the key prefix and the commands. The password stays the same. So a user from before gets{" "}
          <Ui>App with cache and jobs</Ui> without a change in the application. If somebody added rules by hand, they
          are named first, and they go only when you agree.
        </Term>
        <Term name="Reveal">Shows the saved password. Nothing changes.</Term>
        <Term name="Rotate">
          Makes a new password and saves it. The old one stops working immediately, so change it in every application
          that signs in as this user. A program that is connected goes on until it connects again. Tick{" "}
          <Ui>Also end its open connections</Ui> when the old password is in wrong hands. You type the user name to
          confirm.
        </Term>
        <Term name="Disable">Ends its connections, and blocks new ones until you enable the user again.</Term>
        <Term name="Delete">
          Removes the user and ends its connections. Its keys stay. You type the user name and your Redgres password to
          confirm.
        </Term>
        <Term name="Show these keys">Opens the Keys page at the prefix of the user.</Term>
        <Term name="Delete keys">
          Deletes everything below the prefix, also sessions and jobs that wait. You see how many keys there are, and
          type the prefix and your Redgres password. The user stays.
        </Term>
      </Terms>
      <p>
        <Ui>Stored</Ui> on the page of a user says how many keys it has and about how much memory they take. All users
        share the memory of Redis, so this is where you see who fills it.
      </p>
      <H2>Protected and limited users</H2>
      <p>
        <Ui>Protected</Ui> users, such as <code>default</code>, can be looked at but not changed here. Redgres itself
        signs in as <code>default</code>. <Ui>Limited</Ui> means that a user has rules Redgres cannot show exactly, so
        what you see may be incomplete.
      </p>
      <H2>If a user is refused</H2>
      <p>
        <Ui>Refused lately</Ui> on the page of the user shows what Redis did not allow, how often and when. If the
        command is one that Redgres has tested, <Ui>Allow</Ui> adds it, and the application goes on with the same
        password. If it says <Ui>outside its prefix</Ui>, the application did not put the prefix in front of the name,
        see{" "}
        <DocLink to="redis-connect" at="Set the prefix">
          Set the prefix
        </DocLink>
        .
      </p>
      <p>
        A <Ui>pattern of channels</Ui> begins with the prefix and is refused all the same: Redis allows a pattern only
        when exactly this one stands in the rules of the user. Redgres writes those that Celery needs, and the one of
        Socket.IO for its main namespace. For its other namespaces and for Bull,{" "}
        <DocLink to="redis-connect" at="Set the prefix">
          Set the prefix
        </DocLink>{" "}
        says what to take instead.
      </p>
      <Terms>
        <Term name="WRONGPASS">The user name or the password is wrong, or the user is disabled.</Term>
        <Term name="NOAUTH">The application did not sign in at all. Its settings lack the user or the password.</Term>
        <Term name="NOPERM">The user may not run this command, or the key does not start with its prefix.</Term>
      </Terms>
      <p>Redis remembers this only until it restarts. On the server you see it for all users:</p>
      <Cmd id="redis-denied" />
      <p>If the page says that it cannot read the list because a name in it is too long, empty the list:</p>
      <Cmd id="redis-denied-empty" />
    </>
  );
}

export function RedisConnect() {
  return (
    <>
      <Lead>
        Redis answers on this server only: programs on port 6380, and containers over a Docker network. An application
        needs the URL of a Redis ACL user, and has to begin its keys with the prefix of that user.
      </Lead>
      <H2>In four steps</H2>
      <ol>
        <li>
          Create a user for the application on <Ui>ACL users</Ui>. Give it a key prefix, such as <code>shop</code>. See{" "}
          <DocLink to="redis-acl-users" at="Create a user" />.
        </li>
        <li>
          Copy its URL, from the ticket or later from the page of the user: the one for programs, or the one for
          containers. The copied URL contains the real password. Put it into the settings of your application, not into
          its source code.
        </li>
        <li>
          Let the application begin every key with the prefix and a colon, such as <code>shop:cart:81</code>. Redis
          refuses every other key. Most libraries have a setting for it:{" "}
          <DocLink to="redis-connect" at="Set the prefix">
            Set the prefix
          </DocLink>
          .
        </li>
        <li>
          If the application runs on another machine, start an SSH tunnel there first:{" "}
          <DocLink to="redis-connect" at="From another machine">
            From another machine
          </DocLink>
          . The URL stays the same.
        </li>
      </ol>
      <H2>What is reachable from where</H2>
      <Terms>
        <Term name="On this server">
          Host <code>127.0.0.1</code>, port <code>6380</code>.
        </Term>
        <Term name="In a container on this server">
          Host <code>redgres-redis</code>, port <code>6379</code>, once the container is on the network of Redis. In a
          container, <code>127.0.0.1</code> is the container itself.
        </Term>
        <Term name="On another machine">
          Not directly, also not with a domain. The name <code>rs</code> of your domain is kept for a later version. Use
          an SSH tunnel.
        </Term>
      </Terms>
      <p>
        The connection is not encrypted. That is safe for programs on this server and inside an SSH tunnel. Containers
        of several websites should not share one network for it, see{" "}
        <DocLink to="redis-connect" at="Keep websites apart">
          Keep websites apart
        </DocLink>
        . Never open port 6380 to the internet.
      </p>
      <H2>From a container on this server</H2>
      <p>
        Give each website a Docker network that only its containers and Redis are on. Redis answers there as{" "}
        <code>redgres-redis:6379</code>. Make it once, with the name of your website for <code>shop</code>:
      </p>
      <Cmd id="redis-own-network" />
      <p>
        Then name the network in the Compose file of the website. Write the name of your service for <code>app</code>:
      </p>
      <Example title="In your Compose file">{composeLines("shop")}</Example>
      <p>
        Leave <code>default</code> in the list, because the new network has no way to the internet and none to the other
        services of your file. A container that runs already can join without a restart:
      </p>
      <Cmd id="redis-join-container" />
      <p>
        When Compose makes that container again, it is out of the network, so write the lines into the file as well.
        Then copy the URL for <Ui>Containers on this server</Ui> from the page of the user. That page also has these
        commands and lines, with the name filled in and a range of addresses for the network.
      </p>
      <p>
        Redis stays on these networks when Redgres updates it. If you make its container again yourself, for example
        after you restored a backup by hand, run the second line of the first command again for each website.
      </p>
      <p>
        Docker itself has addresses for about 30 networks, and each project of Compose takes one. When it says that all
        address pools are used up, name a small range in the first line, such as <code>--subnet 10.99.1.0/27</code>,
        with another number in the place of the 1 for each website. The commands on the page of a user do that already.
      </p>
      <p>
        A container with <code>network_mode: host</code> cannot join. It is like a program on this server, so it uses{" "}
        <code>127.0.0.1:6380</code> and the URL for <Ui>Programs on this server</Ui>.
      </p>
      <H2>Keep websites apart</H2>
      <p>
        Redgres itself makes a network with the name <code>redgres</code>, and Redis is always on it. With one website
        you can use it in place of one of your own. But all containers on a network reach each other on every port, also
        on one you never opened. And nothing there is encrypted: somebody who breaks into one of them can read the Redis
        passwords of the others. So never put two websites on the same one.
      </p>
      <p>
        If the page of a user shows only one URL, Redis is not in the network <code>redgres</code>. The upgrade then
        said why, for example because you have a network with this name yourself. Start the upgrade again when that is
        solved.
      </p>
      <Cmd id="redis-network" />
      <H2>From another machine</H2>
      <Example title="On the other machine">ssh -N -L 6380:127.0.0.1:6380 root@SERVER</Example>
      <p>
        SERVER is the address of this server. While the command runs, the copied URL works on that machine as well,
        because the tunnel answers there on <code>127.0.0.1</code> and port <code>6380</code>. If this port is taken
        there, write <code>-L 16380:127.0.0.1:6380</code> and change the port in the URL to 16380.
      </p>
      <p>
        Every request travels through the tunnel, so a cache is slower than on the same server. For an application that
        runs day and night, let a service start the tunnel, with an SSH user of its own that may do nothing else.
      </p>
      <H2>Set the prefix</H2>
      <p>
        These settings are for the prefix <code>shop</code>. They put it in front of every key and every channel.
      </p>
      <Terms>
        <Term name="BullMQ and Bull">
          <code>{`prefix: "shop:bull"`}</code> in the options of every Queue, Worker and QueueEvents. BullMQ refuses{" "}
          <code>keyPrefix</code> of ioredis. The older Bull listens to some of its events with a pattern, such as{" "}
          <code>waiting</code> and <code>global:active</code>, and that is refused. Its jobs run, and BullMQ has no such
          limit. Of BullMQ only <code>getWorkers()</code> is refused, because it asks Redis who else is connected.
        </Term>
        <Term name="n8n">
          In queue mode it needs two settings, for n8n and for each worker: <code>QUEUE_BULL_PREFIX=shop:bull</code> and{" "}
          <code>N8N_REDIS_KEY_PREFIX=shop</code>, the second one without a colon.
        </Term>
        <Term name="Laravel">
          <code>REDIS_PREFIX=shop:</code> in <code>.env</code>, with Horizon also{" "}
          <code>HORIZON_PREFIX=shop:horizon:</code>. <code>php artisan cache:clear</code> wants to empty all of Redis,
          so it is refused.
        </Term>
        <Term name="Celery">
          <code>{`{"global_keyprefix": "shop:"}`}</code> as <code>broker_transport_options</code>, and as{" "}
          <code>result_backend_transport_options</code> too.
        </Term>
        <Term name="RQ">
          It has no setting. All its keys begin with <code>rq:</code>, so give its user the prefix <code>rq</code>.
        </Term>
        <Term name="Django">
          <code>{`"KEY_PREFIX": "shop"`}</code> in <code>CACHES</code>. <code>cache.clear()</code> wants to empty all of
          Redis, so it is refused; with django-redis use <code>{`cache.delete_pattern("*")`}</code>. Take{" "}
          <code>cache.iter_keys()</code> in the place of <code>cache.keys()</code>, which would stop Redis for everybody
          while it looks. For Channels <code>{`"prefix": "shop:asgi"`}</code>.
        </Term>
        <Term name="Dramatiq">
          <code>{`namespace="shop:dramatiq"`}</code> for the RedisBroker.
        </Term>
        <Term name="Socket.IO">
          <code>{`{ key: "shop:socket.io" }`}</code> as the third value of <code>createAdapter</code>. It works with the
          main namespace only. If you use others, such as <code>/admin</code>, take <code>createShardedAdapter</code> of
          the same package, with <code>{`{ channelPrefix: "shop:socket.io" }`}</code>. The adapter for streams also
          takes <code>streamName</code> and <code>sessionKeyPrefix</code>, so begin both with <code>shop:</code>.
        </Term>
        <Term name="WordPress">
          For Redis Object Cache, <code>WP_REDIS_PREFIX</code> is <code>shop:</code> and{" "}
          <code>WP_REDIS_SELECTIVE_FLUSH</code> is <code>true</code>, both in <code>wp-config.php</code>. The parts of
          the URL go there as well, as <code>WP_REDIS_HOST</code>, <code>WP_REDIS_PORT</code>,{" "}
          <code>WP_REDIS_USERNAME</code> and <code>WP_REDIS_PASSWORD</code>. Then press <Ui>Enable Object Cache</Ui> on
          the page of the plug-in. The command <code>wp redis enable</code> wants to empty all of Redis first and gives
          up when that is refused. After you turned the cache off and on again, press <Ui>Flush Cache</Ui>, or the
          website shows what it had before.
        </Term>
        <Term name="Rails">
          <code>{`namespace: "shop"`}</code> for the cache, also when the sessions are in it. Action Cable does not work
          with it: it always listens on one channel without a prefix, and Redis refuses that. Take Solid Cable, or
          PostgreSQL with <code>adapter: postgresql</code> in <code>config/cable.yml</code>. The second one uses the
          connection in <code>config/database.yml</code>, and works only when that is the direct URL.
        </Term>
        <Term name="Sidekiq">
          It has no prefix since version 7, so it does not work with a Redis that several applications share. Give it a
          Redis of its own.
        </Term>
        <Term name="Gitea">
          <code>?prefix=shop:</code> at the end of the Redis URL, for sessions and for the cache. Leave its queue on{" "}
          <code>level</code>, which it is by default: in Redis the queue takes no prefix.
        </Term>
        <Term name="ioredis">
          <code>{`keyPrefix: "shop:"`}</code>. It does not change the names of channels, so write <code>shop:</code>{" "}
          before those yourself.
        </Term>
        <Term name="Another library">
          Look in its settings for prefix, namespace or key. It can have several of them: <Ui>Refused lately</Ui> on the
          page of the user names the keys that still lack the prefix. Without such a setting it fits only when all its
          keys begin with the same word, like those of RQ.
        </Term>
      </Terms>
      <H2>Examples</H2>
      <p>
        Most libraries take the whole URL. Put the copied one into the environment variable <code>REDIS_URL</code>, and
        begin the keys with your own prefix instead of <code>shop:</code>.
      </p>
      <Example title="As a URL">redis://ACL_USER:PASSWORD@127.0.0.1:6380/0</Example>
      <Example title="Node.js with redis">
        {`import { createClient } from "redis";

const client = createClient({ url: process.env.REDIS_URL });
client.on("error", console.error);

await client.connect();
await client.set("shop:hello", "world", { EX: 60 });`}
      </Example>
      <Example title="Node.js with ioredis">
        {`import Redis from "ioredis";

const redis = new Redis(process.env.REDIS_URL, { keyPrefix: "shop:" });
await redis.set("hello", "world", "EX", 60);`}
      </Example>
      <p>
        <code>keyPrefix</code> puts the prefix in front of every key, so the application writes <code>hello</code> and
        Redis gets <code>shop:hello</code>.
      </p>
      <Example title="Python with redis">
        {`import os
import redis

r = redis.Redis.from_url(os.environ["REDIS_URL"], decode_responses=True)
r.set("shop:hello", "world", ex=60)`}
      </Example>
      <Example title="Go with go-redis">
        {`options, err := redis.ParseURL(os.Getenv("REDIS_URL"))
if err != nil {
	panic(err)
}
rdb := redis.NewClient(options)
err = rdb.Set(ctx, "shop:hello", "world", time.Minute).Err()`}
      </Example>
      <p>
        Some programs ask for each part by itself, like the next one. Replace ACL_USER with the name of the user, and
        put its password into <code>REDIS_PASSWORD</code>. <Ui>Reveal</Ui> on the page of the user shows both.
      </p>
      <Example title="PHP with phpredis">
        {`$redis = new Redis();
$redis->connect('127.0.0.1', 6380);
$redis->auth(['ACL_USER', getenv('REDIS_PASSWORD')]);
$redis->set('shop:hello', 'world', 60);`}
      </Example>
      <H2>If it does not connect</H2>
      <Terms>
        <Term name="Connection refused">
          Wrong port, <code>127.0.0.1</code> inside a container, or Redis is down.
        </Term>
        <Term name="The name redgres-redis is not found">
          The container is not on the network of Redis. See{" "}
          <DocLink to="redis-connect" at="From a container on this server">
            From a container on this server
          </DocLink>
          .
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
      <p>
        If Redis answers BUSY, a script of one application does not come to an end, and all others wait for it. This
        ends the script. Then correct that application, or disable its user.
      </p>
      <Cmd id="redis-script-kill" />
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
          Redis writes to its log file about once a second. If the server loses power, the last two seconds can be
          missing. A normal restart loses nothing.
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
      <H2>If Redis cannot read its data</H2>
      <p>
        After a power cut Redis leaves out a damaged end of its file by itself, and starts. When more is damaged, or
        with Redis 8.2, it ends at every start until somebody helps. Its log says “reading the append only file” then.
      </p>
      <Cmd id="logs-redis" />
      <p>
        With a good backup the simplest way is to{" "}
        <DocLink to="restore" at="Redis">
          restore Redis
        </DocLink>
        . It works although Redis does not run. All keys go back to the time of the backup.
      </p>
      <p>
        The other way keeps everything that stands before the damage. Run these as root, one after the other. The first
        stops Redis and copies its data, which needs the room of the data once more:
      </p>
      <Cmd id="redis-repair-copy" />
      <Cmd id="redis-repair" />
      <Cmd id="redis-repair-start" />
      <p>When the second one finds no damage or cannot read the file at all, restore Redis from a backup.</p>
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
        The backups hold Redis as well, but the last one can be a day old or more. Keep what you cannot lose in
        PostgreSQL. See{" "}
        <DocLink to="restore" at="Redis">
          Restore a database
        </DocLink>{" "}
        for the way back.
      </p>
    </>
  );
}
