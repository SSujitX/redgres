import type { ServerSystem } from "../../serverSystem";
import { joinCommand } from "../redis/containers";
import { extensionSource, firewallLog, rhelCommands } from "./commandsRhel";

/**
 * Every server command of the documentation, as data. The articles, the page "All commands" and
 * the terminal read this list with commandsFor. Each text is typed in a root shell, exactly as it stands here.
 * Words in capitals are placeholders, and the note explains them.
 */
export type CommandEffect = "changes" | "stops";

export type CommandGroupId =
  | "services"
  | "logs"
  | "postgres"
  | "pgbouncer"
  | "move-in"
  | "redis"
  | "backups"
  | "restore"
  | "by-hand"
  | "domain"
  | "network"
  | "updates"
  | "sign-in"
  | "terminal"
  | "health"
  | "files";

export type ServerCommand = {
  id: string;
  group: CommandGroupId;
  title: string;
  text: string;
  /** What to expect, what a placeholder stands for, and what an effect means. */
  note?: string;
  /** Missing for a command that only reads. */
  effect?: CommandEffect;
  /** Typed over SSH: it turns the terminal on, removes what the terminal runs in, or is for a server without an account. */
  overSsh?: true;
};

export const commandGroups: readonly { id: CommandGroupId; title: string }[] = [
  { id: "services", title: "Services" },
  { id: "logs", title: "Logs" },
  { id: "postgres", title: "PostgreSQL" },
  { id: "pgbouncer", title: "PgBouncer" },
  { id: "move-in", title: "From another server" },
  { id: "redis", title: "Redis" },
  { id: "backups", title: "Backups" },
  { id: "restore", title: "Restore" },
  { id: "by-hand", title: "Restore by hand" },
  { id: "domain", title: "Domain and certificates" },
  { id: "network", title: "Network and firewall" },
  { id: "updates", title: "Updates and removal" },
  { id: "sign-in", title: "Sign-in and passwords" },
  { id: "terminal", title: "Terminal" },
  { id: "health", title: "Server health" },
  { id: "files", title: "Files and settings" },
];

const psql = "runuser -u postgres -- psql -P pager=off";
const redisCli = 'REDISCLI_AUTH="$(cat /etc/redgres/redis.pass)" docker exec -e REDISCLI_AUTH redgres-redis redis-cli';
const poolerSql =
  'PGREQUIREAUTH=scram-sha-256 PGPASSWORD="$(cat /etc/redgres/postgres.pass)" psql -h 127.0.0.1 -p 6432 -U redgres_admin -d pgbouncer -P pager=off -c';
const raw = "https://raw.githubusercontent.com/SSujitX/redgres/master";

/**
 * The owner of a database chooses its settings, also where PostgreSQL looks for an operator first. Without this one a
 * query of the administrator could run a function that a website has put there.
 */
export const catalogOnly = "PGOPTIONS='-c search_path=pg_catalog'";

/**
 * SQL that a website or a stranger had a hand in goes to a psql that runs as root. With \! psql starts a program, and
 * the settings of the database decide where a string ends and such a command could begin. Between \restrict and
 * \unrestrict, with a key that nobody can guess, psql sends SQL and refuses every command of its own.
 * psql also starts what stands behind a \! in one of its variables. So a value that \gset takes out of such a database
 * is cast to a type of pg_catalog by its full name: the website can have types called regclass and oid as well.
 */
const plainStrings = "PGOPTIONS='-c standard_conforming_strings=on -c client_encoding=UTF8'";
const restrictKey = "K=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \\n')";

/**
 * For the administrator, before he counts. A website could put a view in the place of a table in between, and a view runs
 * its functions with the rights of whoever reads it. An older PostgreSQL does not know the setting and goes on.
 */
export const noViewsSql = `SELECT set_config(name, 'view', false) FROM pg_settings WHERE name = 'restrict_nonsystem_relation_kind' \\g /dev/null`;

/** Also for the old server, where the article on moving asks the same. */
export const countRowsSql = `SELECT format('SELECT %L, count(*) FROM %I.%I', nspname || '.' || relname, nspname, relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace
WHERE relkind IN ('r', 'p') AND NOT relispartition AND nspname !~ '^(pg_|information_schema$)'
ORDER BY nspname, relname \\gexec`;

/** As they are typed on Ubuntu and Debian. */
const debianCommands: readonly ServerCommand[] = [
  /* ---------------------------------------------------------- Services */
  {
    id: "services-list",
    group: "services",
    title: "List every service of Redgres and its state",
    text: "systemctl list-units --all --no-pager 'redgres*' 'cloudflared-redgres*' 'postgresql@*' 'pgbouncer*' 'docker.service'",
    note: "“active” is good. The backup and the certificate service are “inactive” between two runs, which is normal.",
  },
  {
    id: "services-containers",
    group: "services",
    title: "List the containers: Redis, pgAdmin and Redis Insight",
    text: "docker ps --all --filter name=redgres-",
    note: "The column STATUS must begin with “Up”.",
  },
  {
    id: "services-failed",
    group: "services",
    title: "Show services that failed",
    text: "systemctl --failed --no-pager",
    note: "“0 loaded units listed” means that nothing failed.",
  },
  {
    id: "redgres-status",
    group: "services",
    title: "Is the console running?",
    text: "systemctl status redgres.service --no-pager",
  },
  {
    id: "redgres-health",
    group: "services",
    title: "Does the console answer?",
    text: "curl -fsS http://127.0.0.1:8790/api/v1/healthz",
    note: "Any answer without an error is good. When it waits and nothing comes, the console does not run: press Ctrl+C and read its log.",
  },
  {
    id: "redgres-version",
    group: "services",
    title: "Which version of Redgres is running?",
    text: "/opt/redgres/current/redgres version",
  },
  {
    id: "redgres-restart",
    group: "services",
    title: "Restart the console",
    text: "systemctl restart redgres.service",
    effect: "stops",
    note: "The console is away for a few seconds. PostgreSQL, PgBouncer and Redis go on, and so do your applications.",
  },
  {
    id: "redgres-stop",
    group: "services",
    title: "Stop the console",
    text: "systemctl stop redgres.service",
    effect: "stops",
    note: "Nobody can open the console until you start it again over SSH. The databases go on. The command says that some sockets are still active. That is right: root keeps the ports of the console, so that no other program can take them.",
  },
  {
    id: "redgres-start",
    group: "services",
    title: "Start the console",
    text: "systemctl start redgres.service",
    effect: "changes",
    note: "Starts the console after it was stopped.",
  },
  {
    id: "docker-status",
    group: "services",
    title: "Is Docker running?",
    text: "systemctl status docker.service --no-pager",
    note: "Redis, pgAdmin and Redis Insight run in Docker.",
  },
  {
    id: "docker-restart",
    group: "services",
    title: "Restart Docker",
    text: "systemctl restart docker.service",
    effect: "stops",
    note: "Restarts every container on this server, Redis included. Applications lose their Redis connection for some seconds.",
  },
  {
    id: "pgadmin-restart",
    group: "services",
    title: "Restart pgAdmin",
    text: "docker restart redgres-pgadmin",
    effect: "stops",
    note: "Restarts only pgAdmin, and starts it when it was stopped. The databases go on.",
  },
  {
    id: "redisinsight-restart",
    group: "services",
    title: "Restart Redis Insight",
    text: "docker restart redgres-redisinsight",
    effect: "stops",
    note: "Restarts only Redis Insight, and starts it when it was stopped. Redis goes on.",
  },
  {
    id: "timers-list",
    group: "services",
    title: "Show when the planned jobs run next",
    text: "systemctl list-timers --all --no-pager",
    note: "redgres-backup.timer looks every half hour whether a backup is due, and redgres-tls-issue.timer every hour after the certificate of your domain. certbot.timer renews certificates too.",
  },

  /* -------------------------------------------------------------- Logs */
  {
    id: "logs-redgres",
    group: "logs",
    title: "Log of the console",
    text: "journalctl --namespace=+redgres -u redgres -n 200 --no-pager",
    note: "-n is the number of lines, the newest last. Redgres writes to a journal of its own: without --namespace you only see when it started and stopped.",
  },
  {
    id: "logs-redgres-hour",
    group: "logs",
    title: "Log of the console, last hour",
    text: 'journalctl --namespace=+redgres -u redgres --since "1 hour ago" --no-pager',
  },
  {
    id: "logs-redgres-follow",
    group: "logs",
    title: "Watch the log of the console",
    text: "journalctl --namespace=+redgres -u redgres -f",
    note: "New lines appear as they are written. Ctrl+C ends it.",
  },
  {
    id: "logs-backup",
    group: "logs",
    title: "Log of the backups",
    text: "journalctl -u redgres-backup.service -u redgres-backup-due.service -u redgres-copies.service -n 100 --no-pager",
  },
  {
    id: "logs-terminal",
    group: "logs",
    title: "Log of the terminal",
    text: "journalctl -u redgres-terminal.service -n 100 --no-pager",
    note: "Who opened the terminal and when. What was typed is not recorded there.",
  },
  {
    id: "logs-tunnel",
    group: "logs",
    title: "Log of the Cloudflare Tunnel",
    text: "journalctl -u cloudflared-redgres.service -n 100 --no-pager",
  },
  {
    id: "logs-certificates",
    group: "logs",
    title: "Log of the certificates",
    text: "journalctl -u redgres-tls-issue.service -u certbot.service -n 100 --no-pager",
  },
  {
    id: "logs-certbot",
    group: "logs",
    title: "Detailed log of Let's Encrypt",
    text: "tail -n 100 /var/log/letsencrypt/letsencrypt.log",
    note: "The file exists after the first certificate was requested.",
  },
  {
    id: "logs-postgres",
    group: "logs",
    title: "Log of PostgreSQL",
    text: "tail -n 100 /var/log/postgresql/postgresql-*-main.log",
    note: "PostgreSQL writes the text of failed statements, so data of your projects can stand there.",
  },
  {
    id: "logs-pgbouncer",
    group: "logs",
    title: "Log of PgBouncer",
    text: "tail -n 100 /var/log/postgresql/pgbouncer.log",
  },
  {
    id: "logs-redis",
    group: "logs",
    title: "Log of Redis",
    text: "docker logs --tail 100 redgres-redis",
    note: "A power cut can damage this log, too. When the newest line is old, use --tail 20: Docker shows nothing behind the damage.",
  },
  {
    id: "logs-pgadmin",
    group: "logs",
    title: "Log of pgAdmin",
    text: "docker logs --tail 100 redgres-pgadmin",
  },
  {
    id: "logs-redisinsight",
    group: "logs",
    title: "Log of Redis Insight",
    text: "docker logs --tail 100 redgres-redisinsight",
  },
  {
    id: "logs-docker",
    group: "logs",
    title: "Log of Docker",
    text: "journalctl -u docker.service -n 100 --no-pager",
  },
  {
    id: "logs-errors",
    group: "logs",
    title: "Every error since the server started",
    text: "journalctl -b -p err -n 200 --no-pager",
  },
  {
    id: "logs-kernel",
    group: "logs",
    title: "Messages of the kernel",
    text: "journalctl -k -n 100 --no-pager",
    note: "Disks, memory and network cards report here.",
  },
  {
    id: "logs-firewall",
    group: "logs",
    title: "Connections the firewall blocked",
    text: "journalctl -k -g 'UFW BLOCK' -n 50 --no-pager",
    note: "Empty when the firewall is off or blocked nothing.",
  },
  {
    id: "logs-packages",
    group: "logs",
    title: "Which packages were installed or updated",
    text: "tail -n 100 /var/log/dpkg.log",
  },
  {
    id: "logs-size",
    group: "logs",
    title: "How much space the journal takes",
    text: "journalctl --namespace=+redgres --disk-usage",
  },
  {
    id: "logs-vacuum",
    group: "logs",
    title: "Delete old journal entries",
    text: "journalctl --vacuum-time=14d",
    effect: "changes",
    note: "Deletes journal files older than 14 days. They cannot be brought back.",
  },
  {
    id: "logs-tidy",
    group: "logs",
    title: "Shorten the logs to their limit now",
    text: "systemctl start redgres-logs-tidy.service",
    effect: "changes",
    note: "Deletes the oldest logs over the limit chosen in Settings. It runs every hour by itself.",
  },
  {
    id: "logs-debug-on",
    group: "logs",
    title: "Make the console log more",
    text: "sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env\nprintf 'REDGRES_LOG_LEVEL=debug\\n' >> /etc/redgres/redgres.env\nsystemctl restart redgres.service",
    effect: "changes",
    note: "Changes one setting and restarts the console. It never logs passwords. Turn it off again when you are done.",
  },
  {
    id: "logs-debug-off",
    group: "logs",
    title: "Go back to the normal amount",
    text: "sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env\nsystemctl restart redgres.service",
    effect: "changes",
    note: "Removes the setting and restarts the console.",
  },

  /* -------------------------------------------------------- PostgreSQL */
  {
    id: "postgres-clusters",
    group: "postgres",
    title: "Which PostgreSQL runs here, and is it online?",
    text: "pg_lsclusters",
    note: "Shows the version (17, 18 or 19), the port, the state and the log file.",
  },
  {
    id: "postgres-ready",
    group: "postgres",
    title: "Does PostgreSQL accept connections?",
    text: "pg_isready -h 127.0.0.1 -p 5432",
  },
  {
    id: "postgres-status",
    group: "postgres",
    title: "Status of the PostgreSQL service",
    text: "systemctl status 'postgresql@*-main.service' --no-pager",
  },
  {
    id: "postgres-restart",
    group: "postgres",
    title: "Restart PostgreSQL",
    text: "systemctl restart 'postgresql@*-main.service'",
    effect: "stops",
    note: "Ends every database connection, also those through PgBouncer. Work that was not committed is rolled back.",
  },
  {
    id: "postgres-start",
    group: "postgres",
    title: "Start PostgreSQL",
    text: "systemctl start postgresql@MAJOR-main",
    effect: "changes",
    note: "Starts PostgreSQL after it was stopped or failed. MAJOR is 17, 18 or 19, as pg_lsclusters shows it.",
  },
  {
    id: "postgres-reload",
    group: "postgres",
    title: "Read the PostgreSQL settings again",
    text: "systemctl reload 'postgresql@*-main.service'",
    effect: "changes",
    note: "Applies changed settings that need no restart. Connections stay.",
  },
  {
    id: "postgres-databases-list",
    group: "postgres",
    title: "List all databases with their size",
    text: `${psql} -c '\\l+'`,
    note: "The line “could not change directory” does no harm.",
  },
  {
    id: "postgres-connections",
    group: "postgres",
    title: "Who is connected?",
    text: `${psql} -c "SELECT datname, usename, state, count(*) FROM pg_stat_activity WHERE datname IS NOT NULL GROUP BY 1, 2, 3 ORDER BY 4 DESC"`,
  },
  {
    id: "postgres-connection-limit",
    group: "postgres",
    title: "How many connections are allowed?",
    text: `${psql} -c "SHOW max_connections"`,
    note: "The limit of the whole server. Each project user has its own limit as well.",
  },
  {
    id: "postgres-running",
    group: "postgres",
    title: "What is PostgreSQL doing right now?",
    text: `${psql} -c "SELECT pid, datname, usename, now() - query_start AS running_for, left(query, 80) AS query FROM pg_stat_activity WHERE state <> 'idle' AND pid <> pg_backend_pid() ORDER BY query_start"`,
    note: "The longest one stands first. The column pid is the number you need to cancel it.",
  },
  {
    id: "postgres-blocked",
    group: "postgres",
    title: "Which queries wait for another one?",
    text: `${catalogOnly} ${psql} -c "SELECT pid, datname, usename, pg_blocking_pids(pid) AS blocked_by, left(query, 80) AS query FROM pg_stat_activity WHERE cardinality(pg_blocking_pids(pid)) > 0"`,
    note: "The column blocked_by holds the pid that has to finish first.",
  },
  {
    id: "postgres-cancel",
    group: "postgres",
    title: "Cancel one query",
    text: `${psql} -c "SELECT pg_cancel_backend(PID)"`,
    effect: "stops",
    note: "Stops the query and keeps the connection. PID is the number from the column pid.",
  },
  {
    id: "postgres-terminate",
    group: "postgres",
    title: "End one connection",
    text: `${psql} -c "SELECT pg_terminate_backend(PID)"`,
    effect: "stops",
    note: "Ends the connection and rolls back its work. PID is the number from the column pid.",
  },
  {
    id: "postgres-terminate-user",
    group: "postgres",
    title: "End every connection of one user",
    text: `${catalogOnly} ${psql} -v user=PROJECT_USER <<<"SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE usename = :'user'"`,
    effect: "stops",
    note: "Ends the connections and rolls back their work. PROJECT_USER is the name of the user. The answer is the number of connections.",
  },
  {
    id: "postgres-take-over",
    group: "postgres",
    title: "Hand a user over to Redgres",
    text: `unset ROLE
ROLE=PROJECT_USER
${catalogOnly} \\
  runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -v role="$ROLE" <<'SQL'
SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = :'role') AS here, NOT EXISTS (
  SELECT FROM pg_roles r JOIN pg_roles g ON pg_has_role(r.oid, g.oid, 'MEMBER')
  WHERE r.rolname = :'role' AND (g.rolsuper OR g.rolcreatedb OR g.rolcreaterole
    OR g.rolreplication OR g.rolbypassrls OR g.rolname LIKE 'pg\\_%')
) AS safe \\gset
\\if :here
\\if :safe
GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE;
\\echo Redgres manages :role now.
\\else
\\echo :role has rights of an administrator. Nothing was changed.
\\endif
\\else
\\echo There is no user :role here.
\\endif
SQL`,
    effect: "changes",
    note: "PROJECT_USER is the user that somebody made by hand, and the owner of its database. Redgres may then give it a new password, copy, restore and delete its databases. The user, its password and its rights stay as they are. A user with rights of an administrator is refused.",
  },
  {
    id: "postgres-own-user",
    group: "postgres",
    title: "Give a database a new user of its own",
    text: `unset DB ROLE
DB=DATABASE
ROLE=PROJECT_USER
runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -v db="$DB" -v role="$ROLE" --single-transaction <<'SQL'
CREATE ROLE :"role" LOGIN CONNECTION LIMIT 20;
GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE;
ALTER DATABASE :"db" OWNER TO :"role";
SQL`,
    effect: "changes",
    note: "For a database that belongs to an administrator, such as postgres. DATABASE is the database, and PROJECT_USER is a name that no user has yet, such as app_shop. The database belongs to that user afterwards, and the page Databases lists it. The user has no password until you choose Rotate on the database.",
  },
  {
    id: "postgres-give-owner",
    group: "postgres",
    title: "Give everything in a database to its user",
    text: `unset DB
DB=DATABASE
PGOPTIONS='-c role=none -c local_preload_libraries= -c search_path=pg_catalog -c lock_timeout=10s' \\
  runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -d "$DB" <<'SQL'
SELECT r.rolname AS owner, r.rolsuper AS super
FROM pg_database d JOIN pg_roles r ON r.oid = d.datdba WHERE d.datname = current_database() \\gset
\\if :super
\\echo The database itself belongs to :owner, an administrator. Nothing was changed.
\\else
CREATE TEMPORARY TABLE thing AS
SELECT t.kind, t.class::oid AS class, t.id, t.owner FROM (
  SELECT CASE relkind WHEN 'v' THEN 'VIEW' WHEN 'm' THEN 'MATERIALIZED VIEW' WHEN 'S' THEN 'SEQUENCE'
    WHEN 'c' THEN 'TYPE' ELSE 'TABLE' END, 'pg_class'::regclass, oid, relowner
  FROM pg_class c WHERE relkind IN ('r', 'p', 'v', 'm', 'S', 'c') AND relpersistence <> 't'
    -- The sequence of a column goes with its table.
    AND NOT (relkind = 'S' AND EXISTS (SELECT FROM pg_depend d
      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a', 'i')))
  UNION ALL SELECT 'TYPE', 'pg_type', oid, typowner FROM pg_type t WHERE typrelid = 0 AND typtype <> 'm'
    AND NOT EXISTS (SELECT FROM pg_type e WHERE e.typarray = t.oid)
  UNION ALL SELECT 'ROUTINE', 'pg_proc', oid, proowner FROM pg_proc
  UNION ALL SELECT 'SCHEMA', 'pg_namespace', oid, nspowner FROM pg_namespace WHERE nspname !~ '^pg_'
  UNION ALL SELECT 'COLLATION', 'pg_collation', oid, collowner FROM pg_collation
  UNION ALL SELECT 'CONVERSION', 'pg_conversion', oid, conowner FROM pg_conversion
  UNION ALL SELECT 'OPERATOR', 'pg_operator', oid, oprowner FROM pg_operator
  UNION ALL SELECT 'OPERATOR CLASS', 'pg_opclass', oid, opcowner FROM pg_opclass
  UNION ALL SELECT 'OPERATOR FAMILY', 'pg_opfamily', oid, opfowner FROM pg_opfamily
  UNION ALL SELECT 'STATISTICS', 'pg_statistic_ext', oid, stxowner FROM pg_statistic_ext
  UNION ALL SELECT 'TEXT SEARCH CONFIGURATION', 'pg_ts_config', oid, cfgowner FROM pg_ts_config
  UNION ALL SELECT 'TEXT SEARCH DICTIONARY', 'pg_ts_dict', oid, dictowner FROM pg_ts_dict
  UNION ALL SELECT 'LARGE OBJECT', 'pg_largeobject', oid, lomowner FROM pg_largeobject_metadata
) t (kind, class, id, owner)
WHERE t.id >= 16384 AND t.owner <> (SELECT oid FROM pg_roles WHERE rolname = :'owner')
  -- What belongs to an extension stays with it.
  AND NOT EXISTS (SELECT FROM pg_depend d WHERE d.classid = t.class AND d.objid = t.id AND d.deptype = 'e');
SELECT format('GRANT USAGE ON SCHEMA %I TO %I', n.nspname, :'owner')
FROM thing t JOIN pg_namespace n ON t.kind = 'SCHEMA' AND n.oid = t.id
WHERE n.oid IN (SELECT extnamespace FROM pg_extension) \\gexec
DELETE FROM thing WHERE kind = 'SCHEMA' AND id IN (SELECT extnamespace FROM pg_extension);
SELECT format('ALTER %s %s OWNER TO %I', kind, i.identity, :'owner')
FROM thing, pg_identify_object(class, id, 0) i ORDER BY kind = 'ROUTINE', id \\gexec
SELECT count(*) AS changed FROM thing \\gset
\\echo :changed things in :DBNAME belong to :owner now.
\\endif
SQL`,
    effect: "changes",
    note: "DATABASE is the database. Its tables, views, sequences, types, functions and schemas belong to the user of the database afterwards. What belongs to an extension stays with it. No row is touched, and it can run again. If a program holds a table for longer than ten seconds, it stops there; then run it again.",
  },
  {
    id: "postgres-prepared",
    group: "postgres",
    title: "Which prepared transactions were never finished?",
    text: `${psql} -c "SELECT gid, prepared, owner, database FROM pg_prepared_xacts ORDER BY prepared"`,
    note: "Empty on most servers. One that is hours old belongs to a program that was lost in the middle.",
  },
  {
    id: "postgres-vacuum",
    group: "postgres",
    title: "Clear the deleted rows of a table",
    text: `${psql} -v schema=public -v table=TABLE DATABASE <<<'VACUUM (VERBOSE, ANALYZE) :"schema".:"table"'`,
    effect: "changes",
    note: "Applications can go on reading and writing. DATABASE and TABLE are their names. For a table such as reporting.invoices put reporting in the place of public, and invoices in the place of TABLE. The answer says how many rows were removed and how many had to stay.",
  },
  {
    id: "postgres-activity-rights",
    group: "postgres",
    title: "Let Redgres see all connections",
    text: `${psql} -c "GRANT pg_read_all_stats TO redgres_admin"`,
    effect: "changes",
    note: "Shows what every connection does, and no rows. redgres_admin is the user that Redgres signs in with; another one stands in REDGRES_POSTGRES_USER.",
  },
  {
    id: "postgres-activity-counters",
    group: "postgres",
    title: "Let Redgres read the counters of the queries",
    text: `${psql} -d postgres -c "CREATE SCHEMA IF NOT EXISTS redgres_stats" -c "CREATE EXTENSION IF NOT EXISTS pg_stat_statements SCHEMA redgres_stats" -c "GRANT USAGE ON SCHEMA redgres_stats TO redgres_admin"`,
    effect: "changes",
    note: "For a PostgreSQL that has loaded pg_stat_statements already. The counters are of the whole server, and this makes them readable in the database postgres.",
  },
  {
    id: "postgres-settings",
    group: "postgres",
    title: "Which settings are in force, and from which file?",
    text: `${psql} -c "SELECT name, setting, unit, sourcefile FROM pg_settings WHERE sourcefile IS NOT NULL ORDER BY name"`,
  },
  {
    id: "postgres-settings-errors",
    group: "postgres",
    title: "Find mistakes in the settings files",
    text: `${psql} -c "SELECT sourcefile, sourceline, name, error FROM pg_file_settings WHERE error IS NOT NULL"`,
    note: "“(0 rows)” means that there is no mistake.",
  },
  {
    id: "postgres-access-rules",
    group: "postgres",
    title: "Who may connect from where?",
    text: `${psql} -c "SELECT line_number, type, database, user_name, address, auth_method, error FROM pg_hba_file_rules"`,
  },
  {
    id: "postgres-shell",
    group: "postgres",
    title: "Open psql as administrator",
    text: "runuser -u postgres -- psql",
    effect: "changes",
    note: "Opens the PostgreSQL command line with every right. What you type there takes effect at once. \\q leaves it.",
  },
  {
    id: "postgres-preloaded",
    group: "postgres",
    title: "Which libraries did PostgreSQL load when it started?",
    text: `${psql} -c "SHOW shared_preload_libraries" -c "SELECT sourcefile, sourceline, setting FROM pg_file_settings WHERE name = 'shared_preload_libraries' ORDER BY seqno"`,
    note: "The first answer is what runs now. The second names every line of the settings files that sets it for the next start, and the last one counts. The file postgresql.auto.conf holds what ALTER SYSTEM set.",
  },
  {
    id: "postgres-preload-remove",
    group: "postgres",
    title: "Let PostgreSQL start again without the libraries Redgres added",
    text: "rm /etc/postgresql/*/main/conf.d/redgres-preload.conf",
    effect: "changes",
    note: "Deletes the file in which the page Extensions names them. It counts from the next restart of PostgreSQL on. Turn pg_stat_statements off in every database first.",
  },
  {
    id: "extension-by-hand",
    group: "postgres",
    title: "Turn an extension on by hand in one database",
    text: `${psql} -v name=NAME DATABASE <<<'SET search_path = public; CREATE EXTENSION :"name"'`,
    effect: "changes",
    note: "NAME is the extension as SQL calls it, such as postgis, and DATABASE the database. Its package has to be installed first. PostgreSQL runs the script of the extension with every right and looks for functions and types in the schema public while it does, so do this only where you trust everything in that schema. The extension then belongs to the administrator of PostgreSQL.",
  },
  {
    id: "extension-uses",
    group: "postgres",
    title: "List what uses an extension in one database",
    text: `${catalogOnly} ${psql} -v name=NAME DATABASE <<'SQL'
WITH RECURSIVE part AS (
  SELECT 'pg_extension'::regclass::oid AS classid, oid AS objid FROM pg_extension WHERE extname = :'name'
  UNION
  SELECT d.classid, d.objid FROM pg_depend d JOIN part p ON d.refclassid = p.classid AND d.refobjid = p.objid
  WHERE d.deptype IN ('e', 'i', 'a', 'x')
)
SELECT DISTINCT pg_describe_object(d.classid, d.objid, d.objsubid) AS uses_it,
  pg_describe_object(d.refclassid, d.refobjid, d.refobjsubid) AS needs
FROM pg_depend d JOIN part p ON d.refclassid = p.classid AND d.refobjid = p.objid
WHERE d.deptype = 'n' AND NOT EXISTS (SELECT FROM part own WHERE own.classid = d.classid AND own.objid = d.objid)
ORDER BY 1, 2
SQL`,
    note: "Only reads. NAME is the extension as SQL calls it, such as vector, and DATABASE the database. Each line is something that keeps the extension from being turned off; a view stands there as its rule. “(0 rows)” means that nothing uses it.",
  },

  /* --------------------------------------------------------- PgBouncer */
  {
    id: "pgbouncer-status",
    group: "pgbouncer",
    title: "Is PgBouncer running?",
    text: "systemctl status pgbouncer.service --no-pager",
  },
  {
    id: "pgbouncer-pools",
    group: "pgbouncer",
    title: "How busy are the pools?",
    text: `${poolerSql} 'SHOW POOLS'`,
    note: "One line for each database and user. cl_waiting above 0 for a long time means that the pool is too small or a query is stuck.",
  },
  {
    id: "pgbouncer-clients",
    group: "pgbouncer",
    title: "Which applications are connected to PgBouncer?",
    text: `${poolerSql} 'SHOW CLIENTS'`,
  },
  {
    id: "pgbouncer-config",
    group: "pgbouncer",
    title: "Which settings does PgBouncer use?",
    text: `${poolerSql} 'SHOW CONFIG'`,
  },
  {
    id: "pgbouncer-reload",
    group: "pgbouncer",
    title: "Read the PgBouncer settings again",
    text: "systemctl reload pgbouncer.service",
    effect: "changes",
    note: "Applies most changes of /etc/pgbouncer/pgbouncer.ini. Connections stay.",
  },
  {
    id: "pgbouncer-restart",
    group: "pgbouncer",
    title: "Restart PgBouncer",
    text: "systemctl restart pgbouncer.service",
    effect: "stops",
    note: "Ends every connection on port 6432. Direct connections on 5432 stay.",
  },

  /* ------------------------------------------------------------- Redis */
  {
    id: "redis-status",
    group: "redis",
    title: "Is the Redis container running?",
    text: "docker compose -f /etc/redgres/redis-compose.yml ps",
  },
  {
    id: "redis-ping",
    group: "redis",
    title: "Does Redis answer?",
    text: "docker exec redgres-redis redis-cli PING",
    note: "The right answer is NOAUTH: Redis is there and asks for a login.",
  },
  {
    id: "redis-memory",
    group: "redis",
    title: "How much memory does Redis use?",
    text: `${redisCli} INFO memory`,
    note: "used_memory_human is what it uses now, maxmemory_human is the limit. 0B means no limit.",
  },
  {
    id: "redis-memory-limit",
    group: "redis",
    title: "Give Redis more memory",
    text: "sed -i '/^maxmemory/d' /etc/redgres/redis.conf && printf 'maxmemory 2gb\\nmaxmemory-policy noeviction\\n' >>/etc/redgres/redis.conf && docker restart redgres-redis",
    effect: "stops",
    note: "Here 2 GB; write what you want in its place, at most a quarter to a half of the server. When that is full, Redis refuses to store more and deletes nothing. Applications lose their connection for some seconds.",
  },
  {
    id: "redis-persistence",
    group: "redis",
    title: "Does Redis save its data?",
    text: `${redisCli} INFO persistence`,
    note: "aof_enabled must be 1, and aof_last_write_status must be ok.",
  },
  {
    id: "redis-key-count",
    group: "redis",
    title: "How many keys are stored?",
    text: `${redisCli} INFO keyspace`,
  },
  {
    id: "redis-evicted",
    group: "redis",
    title: "Did Redis throw keys away?",
    text: `${redisCli} INFO stats`,
    note: "evicted_keys counts keys removed because the memory was full, expired_keys those whose time was over.",
  },
  {
    id: "redis-join-container",
    group: "redis",
    title: "Let a container reach Redis",
    text: joinCommand("shop"),
    effect: "changes",
    note: "shop-redis is the network of its website, and CONTAINER its name, as docker ps shows it. Neither it nor Redis restarts. From then on it reaches Redis as redgres-redis:6379.",
  },
  {
    id: "redis-own-network",
    group: "redis",
    title: "Give a website its own network with Redis",
    text: "docker network create --internal shop-redis\ndocker network connect shop-redis redgres-redis",
    effect: "changes",
    note: "Write the name of the website for shop, in both lines. Redis does not restart. Only containers on this network reach each other there, and Redis as redgres-redis:6379.",
  },
  {
    id: "redis-network",
    group: "redis",
    title: "Is Redis on the network redgres?",
    text: "docker network inspect redgres --format '{{range .Containers}}{{println .Name}}{{end}}'",
    note: "It lists the containers on it, and redgres-redis has to be one of them. A website with a network of its own is not in this list.",
  },
  {
    id: "redis-script-kill",
    group: "redis",
    title: "End a script that blocks Redis",
    text: `${redisCli} SCRIPT KILL`,
    effect: "changes",
    note: "NOTBUSY means that no script runs. UNKILLABLE means that it has changed keys already: then only a restart of Redis ends it.",
  },
  {
    id: "redis-clients",
    group: "redis",
    title: "Who is connected to Redis?",
    text: `${redisCli} CLIENT LIST`,
  },
  {
    id: "redis-users",
    group: "redis",
    title: "List the Redis ACL users",
    text: `${redisCli} ACL USERS`,
  },
  {
    id: "redis-denied",
    group: "redis",
    title: "What did Redis refuse?",
    text: `${redisCli} ACL LOG 10`,
    note: "The last refused sign-ins, commands and keys, with the user and the reason.",
  },
  {
    id: "redis-denied-empty",
    group: "redis",
    title: "Empty the list of what Redis refused",
    text: `${redisCli} ACL LOG RESET`,
    effect: "changes",
    note: "Only the list goes. Keys, users and permissions stay.",
  },
  {
    id: "redis-slow",
    group: "redis",
    title: "Which Redis commands were slow?",
    text: `${redisCli} SLOWLOG GET 10`,
  },
  {
    id: "redis-big-keys",
    group: "redis",
    title: "Find the biggest keys",
    text: `${redisCli} --bigkeys`,
    note: "Looks through all keys, a part at a time. It takes a while in a large Redis.",
  },
  {
    id: "redis-restart",
    group: "redis",
    title: "Restart Redis",
    text: "docker restart redgres-redis",
    effect: "stops",
    note: "Applications lose their connection for some seconds. The data is read again from the disk.",
  },
  {
    id: "redis-repair-copy",
    group: "redis",
    title: "Stop Redis and copy its data",
    text: "docker stop redgres-redis && cp -a /var/lib/redgres/redis/data /var/lib/redgres/redis/data.before-repair",
    effect: "stops",
    note: "Before a repair. Delete the copy when Redis runs and has what you need.",
  },
  {
    id: "redis-repair",
    group: "redis",
    title: "Repair the data of Redis",
    text: `docker run --rm -it --network none --user 999:999 --volumes-from redgres-redis \\
  --entrypoint redis-check-aof "$(docker inspect -f '{{.Config.Image}}' redgres-redis)" \\
  --fix /data/appendonlydir/appendonly.aof.manifest`,
    effect: "changes",
    note: "Only while Redis is stopped, and after a copy. It says where the damage begins and how many bytes it would remove, and asks before it does. Everything behind that place is gone, also when it was good.",
  },
  {
    id: "redis-repair-start",
    group: "redis",
    title: "Start Redis after a repair",
    text: "docker start redgres-redis && sleep 5 && docker logs --tail 20 redgres-redis",
    effect: "changes",
    note: "The last line must be “Ready to accept connections”.",
  },
  {
    id: "redis-start",
    group: "redis",
    title: "Start Redis",
    text: "docker compose -f /etc/redgres/redis-compose.yml up --detach",
    effect: "changes",
    note: "Starts Redis after it was stopped. A warning about orphan containers is normal. Never add --remove-orphans: it would delete pgAdmin and Redis Insight.",
  },
  {
    id: "redis-acl-persist",
    group: "redis",
    title: "Keep Redis users in a file",
    text: '"$(readlink -f /opt/redgres/current)/installer/install.sh" redis-acl-persist',
    effect: "stops",
    note: "Needed once, on a server that says it has no ACL file. Redis restarts and the console stops for some seconds.",
  },

  /* ----------------------------------------------- From another server */
  {
    id: "move-in-get",
    group: "move-in",
    title: "Get the dump from the other server",
    text: `(umask 077; pg_dump -W --format=custom --no-owner --no-privileges --schema=public --file=/root/shop.dump \\
  "host=HOSTNAME port=5432 dbname=NAME user=USER sslmode=require")`,
    effect: "changes",
    note: "HOSTNAME is the name of the other server, NAME the database there, and USER a user who may read all of it. It asks for the password of that user and writes the file /root/shop.dump, which only root can read. It changes nothing on the other server.",
  },
  {
    id: "move-in-name",
    group: "move-in",
    title: "Name the dump, the new database and its user",
    text: `DUMP=/root/shop.dump
DB=DATABASE
ROLE=PROJECT_USER
read -rsp 'Password of this user: ' PGPASSWORD; export PGPASSWORD; echo`,
    note: "The first line is the file. DATABASE and PROJECT_USER are the database that you created here and its user. Only remembers this for the commands that follow, so run them all in the same shell.",
  },
  {
    id: "move-in-extensions",
    group: "move-in",
    title: "Which extensions does the dump need?",
    text: `pg_restore --list "$DUMP" | sed -n 's/^[0-9; ]* EXTENSION - //p'`,
    note: "One name on each line. No line means none. A dump of only one schema never names them.",
  },
  {
    id: "move-in-restore",
    group: "move-in",
    title: "Fill the new database from the dump",
    text: `pg_restore -h 127.0.0.1 -U "$ROLE" -d "$DB" --no-owner --no-privileges --single-transaction \\
  --use-list=<(pg_restore --list "$DUMP" |
    grep -vE '^[0-9; ]* (EXTENSION -|COMMENT - EXTENSION|SCHEMA - public|PUBLICATION|SUBSCRIPTION|EVENT TRIGGER) ') \\
  "$DUMP" && echo "$DB has the data now." || echo 'Nothing was changed.'`,
    effect: "changes",
    note: "Works as the user of the project, so everything belongs to that user. Either all of it comes in or nothing: after an error the database is as before, and you can run it again.",
  },
  {
    id: "move-in-limit",
    group: "move-in",
    title: "Let the user of an import sort a very large index",
    text: `runuser -u postgres -- psql -v user="$ROLE" <<<'ALTER ROLE :"user" SET temp_file_limit = -1'`,
    effect: "changes",
    note: "Only after the error “temporary file size exceeds temp_file_limit”. Then run the import again. When it is done, type the same with RESET temp_file_limit instead of SET temp_file_limit = -1, so that one query of this user cannot fill the disk.",
  },
  {
    id: "move-in-sql",
    group: "move-in",
    title: "Fill the new database from a .sql file",
    text: `${restrictKey}
ls "$DUMP" >/dev/null && { echo "\\\\restrict $K"; awk 'rows { print; if ($0 == "\\\\.") rows = 0; next }
  /^\\\\(un)?restrict [A-Za-z0-9]+$/ { next }
  /^-- ([A-Z][a-z]+ for )?Name: / {
    skip = /; Type: (ACL|DEFAULT ACL|EXTENSION|EVENT TRIGGER|PUBLICATION.*|SUBSCRIPTION.*);/ ||
      /^-- Name: (EXTENSION .*; Type: COMMENT|public; Type: SCHEMA);/ }
  /^-- PostgreSQL database dump complete/ { skip = 0 }
  skip || (before == "" && /^ALTER .* OWNER TO .*;$/) { next }
  /^BEGIN;$/ { large = 1; next }
  /^COMMIT;$/ && large { large = 0; next }
  /^COPY .* FROM stdin;$/ { rows = 1 }
  { before = $0; print }' "$DUMP"; echo "\\\\unrestrict $K"; } |
  psql -X -q -o /dev/null -h 127.0.0.1 -U "$ROLE" -d "$DB" -v ON_ERROR_STOP=1 --single-transaction &&
  echo "$DB has the data now." || echo 'Nothing was changed.'`,
    effect: "changes",
    note: "For a file of pg_dump that you can read as text. Leaves out who owns what and who may do what, because those users do not exist here. A file with commands for psql itself, such as \\connect, is refused. Either all of it comes in or nothing.",
  },
  {
    id: "move-in-count",
    group: "move-in",
    title: "Count the rows of every table",
    text: `psql -X -At -h 127.0.0.1 -U "$ROLE" -d "$DB" <<'SQL'
${countRowsSql}
SQL`,
    note: "One line for each table, with the number of its rows. A large table takes a while.",
  },

  /* ----------------------------------------------------------- Backups */
  {
    id: "backup-status",
    group: "backups",
    title: "When is the next backup, and how did the last one end?",
    text: "/opt/redgres/current/redgres backup status",
    note: "The first line says when automatic backups run and when the next one is due. The others are about the last one: its result, its restore test and its copy.",
  },
  {
    id: "backup-run",
    group: "backups",
    title: "Make a backup now",
    text: "systemctl start redgres-backup.service",
    effect: "changes",
    note: "The same as “Back up now” on the page Backup and restore. The command returns when the backup is done and tested, and shows an error if it failed. Your applications go on.",
  },
  {
    id: "backup-stop",
    group: "backups",
    title: "Cancel the backup that is running",
    text: "systemctl stop redgres-backup.service",
    effect: "stops",
    note: "Ends the running backup. The earlier ones stay as they are.",
  },
  {
    id: "backup-sets",
    group: "backups",
    title: "List the folders of the backups",
    text: "ls -l /var/lib/redgres/backups/sets",
    note: "Each backup has one, with a long number as its name. The directory exists after the first backup.",
  },
  {
    id: "backup-size",
    group: "backups",
    title: "How much space do the backups take?",
    text: "du -sh /var/lib/redgres/backups",
  },
  {
    id: "backup-one-database",
    group: "backups",
    title: "Save one database to a file",
    text: "(umask 077; runuser -u postgres -- pg_dump --format=custom DATABASE > /root/DATABASE.dump)",
    effect: "changes",
    note: "Writes a file in /root that only root can read. DATABASE is the name of the database, in both places.",
  },
  {
    id: "backup-export",
    group: "backups",
    title: "Write the newest backup as one locked file",
    text: "/opt/redgres/current/redgres backup export FILE",
    effect: "changes",
    note: "The same file as a download. It asks for a new password for it. FILE is where it goes, such as /mnt/disk/redgres.age. With “-” in place of FILE it goes to the program behind a pipe, and “--password-file” names a file with the password.",
  },
  {
    id: "backup-copies",
    group: "backups",
    title: "Which copies are at the other place?",
    text: "/opt/redgres/current/redgres backup copies",
    note: "Says how the last copy went, and names those that are there.",
  },
  {
    id: "backup-fetch",
    group: "backups",
    title: "Bring a copy back to this server",
    text: "/opt/redgres/current/redgres backup fetch",
    effect: "changes",
    note: "Loads one into the folder in which you are, and asks which one. It changes nothing else. If it stops, the same command goes on from there. At the end it names the command that restores the file. With a name behind it, it brings that one.",
  },
  {
    id: "backup-copies-allow",
    group: "backups",
    title: "Allow copies to an address in your own network",
    text: "install -d -m 0700 /etc/redgres/copies\necho ADDRESS >> /etc/redgres/copies/allowed-addresses",
    effect: "changes",
    note: "ADDRESS is one address or a network. It counts from the next copy on.",
  },
  {
    id: "backup-copies-password",
    group: "backups",
    title: "Give the copies your present password",
    text: "/opt/redgres/current/redgres backup copies password",
    effect: "changes",
    note: "Asks for your Redgres password. Needed only when the page says so.",
  },
  {
    id: "backup-copies-off",
    group: "backups",
    title: "Send no copies any more",
    text: "/opt/redgres/current/redgres backup copies off",
    effect: "changes",
    note: "For a server whose console you cannot open. It forgets the place with its key and password. The copies there stay.",
  },
  {
    id: "backup-offhost-prepare",
    group: "backups",
    title: "Prepare the directory for your copy command",
    text: "install -d -m 0700 /etc/redgres-offhost\ninstall -m 0600 /dev/null /etc/redgres-offhost/repository\ninstall -m 0600 /dev/null /etc/redgres-offhost/password",
    effect: "changes",
    note: "Creates a directory and two empty files that only root can read. Files of these names are emptied.",
  },
  {
    id: "backup-offhost-restic",
    group: "backups",
    title: "Install restic",
    text: "apt-get install -y restic",
    effect: "changes",
    note: "Installs a program that encrypts a copy and sends it to another server.",
  },
  {
    id: "backup-offhost-script",
    group: "backups",
    title: "Write the copy command for restic",
    text: "cat >/etc/redgres-offhost/copy <<'SCRIPT'\n#!/bin/bash\nset -euo pipefail\nexport RESTIC_REPOSITORY_FILE=/etc/redgres-offhost/repository\nexport RESTIC_PASSWORD_FILE=/etc/redgres-offhost/password\nexec /usr/bin/restic --no-cache backup --host redgres --tag redgres \"$1\"\nSCRIPT\nchmod 0700 /etc/redgres-offhost/copy",
    effect: "changes",
    note: "Writes /etc/redgres-offhost/copy. Redgres runs it after each backup, once the setting names it.",
  },
  {
    id: "backup-offhost-init",
    group: "backups",
    title: "Create the restic repository",
    text: "RESTIC_REPOSITORY_FILE=/etc/redgres-offhost/repository RESTIC_PASSWORD_FILE=/etc/redgres-offhost/password restic init",
    effect: "changes",
    note: "Creates the encrypted store on the other server. Needed once.",
  },
  {
    id: "backup-offhost-set",
    group: "backups",
    title: "Tell Redgres to use the copy command",
    text: "sed -i '/^REDGRES_BACKUP_OFFHOST_COMMAND=/d' /etc/redgres/redgres.env\nprintf 'REDGRES_BACKUP_OFFHOST_COMMAND=/etc/redgres-offhost/copy\\n' >> /etc/redgres/redgres.env\nsystemctl restart redgres.service",
    effect: "changes",
    note: "Changes one setting and restarts the console. The next backup is copied.",
  },

  {
    id: "backup-file-age",
    group: "backups",
    title: "Install the program that opens a backup file",
    text: "apt-get install -y age",
    effect: "changes",
    note: "Installs age. It opens a downloaded backup on any computer, also without Redgres.",
  },
  {
    id: "backup-file-open",
    group: "backups",
    title: "Open a backup file",
    text: "install -d -m 0700 /root/backup && cd /root/backup &&\n  age -d -o backup.tar FILE &&\n  tar -xf backup.tar && rm backup.tar && ls -l",
    effect: "changes",
    note: "FILE is the downloaded file with its whole path, such as /root/redgres-db1-2026-12-25.age. It asks for the password that you chose at the download. When the password is wrong or the file is not complete, it says so and unpacks nothing.",
  },
  {
    id: "backup-file-database",
    group: "backups",
    title: "Put a database from a backup file into another PostgreSQL",
    text: 'pg_restore --no-owner --no-acl -d "host=HOSTNAME user=USER dbname=DATABASE" FILE',
    effect: "changes",
    note: "HOSTNAME is the server with the other PostgreSQL. DATABASE is a new, empty database there, and USER is its owner, whose password it asks for. FILE is the file of the database from README.txt, such as postgres-0003.dump.",
  },
  {
    id: "backup-file-redis",
    group: "backups",
    title: "Look at the keys in a backup file",
    text: "cd /root/backup && install -d redis && cp redis.rdb redis/dump.rdb &&\n  docker run -d --rm --name redgres-backup-redis --network none -v /root/backup/redis:/data redis:8.12.2 &&\n  sleep 3 && docker exec -it redgres-backup-redis redis-cli",
    effect: "changes",
    note: "SCAN 0 lists the first keys, and exit leaves. Then “docker stop redgres-backup-redis” ends this second Redis and removes it.",
  },
  {
    id: "backup-file-delete",
    group: "backups",
    title: "Delete the opened backup file",
    text: "cd / && rm -r /root/backup",
    effect: "changes",
    note: "What it held is no longer locked, and there are passwords in it. The downloaded file stays.",
  },

  /* ----------------------------------------------------------- Restore */
  {
    id: "restore-everything",
    group: "restore",
    title: "Restore everything from a backup file",
    text: "/opt/redgres/current/redgres restore",
    effect: "changes",
    overSsh: true,
    note: "Works on a new server without databases. It asks for the password of the file, shows what is in it, and asks before it begins. If you copied the file here yourself, put its name behind the command. While a restore runs, the same command shows it again.",
  },
  {
    id: "rows-name",
    group: "restore",
    title: "Name the copy, the database and their user",
    text: "FROM=COPY\nTO=DATABASE\nROLE=PROJECT_USER\nread -rsp 'Password of this user: ' PGPASSWORD; export PGPASSWORD; echo",
    note: "COPY is the name of the copy, such as shop_from_20261225. DATABASE is the one in use, and PROJECT_USER is the user of both. Only remembers this for the commands that follow, so run them all in the same shell.",
  },
  {
    id: "rows-count",
    group: "restore",
    title: "Count the rows in the copy and in the database",
    text: 'TABLE=NAME\nfor DB in "$FROM" "$TO"; do\n  psql -X -P pager=off -h 127.0.0.1 -U "$ROLE" -d "$DB" -c "SELECT current_database(), count(*) FROM $TABLE"\ndone',
    note: "NAME is the name of the table, such as public.orders. A name with capitals or spaces needs both kinds of quotes: 'public.\"Order\"'.",
  },
  {
    id: "rows-take-back",
    group: "restore",
    title: "Take back the rows that are missing",
    text: 'pg_dump -h 127.0.0.1 -U "$ROLE" --data-only --rows-per-insert=500 --on-conflict-do-nothing --table-and-children="$TABLE" "$FROM" |\n  grep -v \'^SELECT pg_catalog.setval(\' |\n  psql -X -q -o /dev/null -h 127.0.0.1 -U "$ROLE" -d "$TO" -v ON_ERROR_STOP=1 --single-transaction',
    effect: "changes",
    note: "Adds the rows of the copy whose key the database does not have. What is there stays as it is, so it can run again after an error. It says nothing at the end, also when it added nothing. So count the rows again.",
  },
  {
    id: "table-back",
    group: "restore",
    title: "Bring one table back from the copy",
    text: `TABLE=NAME
pg_dump -h 127.0.0.1 -U "$ROLE" --format=custom --table-and-children="$TABLE" "$FROM" |
  pg_restore -h 127.0.0.1 -U "$ROLE" -d "$TO" --single-transaction &&
  echo "$TABLE is back." || echo 'Nothing was changed.'`,
    effect: "changes",
    note: "NAME is the name of the table, such as public.orders. A name with capitals or spaces needs both kinds of quotes: 'public.\"Order\"'. Brings the table with its rows, indexes, rules and triggers. If a table with this name is still there, nothing is changed.",
  },
  {
    id: "table-back-without",
    group: "restore",
    title: "Bring the table back without rows that point to nothing",
    text: `${restrictKey}
GONE=$(${plainStrings} \\
  psql -X -q -At -h 127.0.0.1 -U "$ROLE" -d "$FROM" -v ON_ERROR_STOP=1 -v name="$TABLE" <<'SQL'
SELECT :'name'::pg_catalog.regclass::pg_catalog.oid AS id \\gset
SET search_path = '';
WITH RECURSIVE part (id) AS (
  SELECT :id::oid
  UNION
  SELECT inhrelid FROM part JOIN pg_inherits ON inhparent = part.id
)
SELECT format(CASE conrelid WHEN confrelid THEN 'DO $$ BEGIN LOOP %s EXIT WHEN NOT FOUND; END LOOP; END $$;' ELSE '%s' END,
  format('DELETE FROM %s t WHERE %s AND NOT EXISTS (SELECT FROM %s p WHERE %s);', conrelid::regclass,
    string_agg(format('t.%I IS NOT NULL', a.attname), ' AND '), confrelid::regclass,
    string_agg(format('p.%I OPERATOR(%I.%s) t.%I', f.attname, nspname, oprname, a.attname), ' AND ')))
FROM pg_constraint c, unnest(conkey, confkey, conpfeqop) AS k (here, there, op), pg_attribute a, pg_attribute f,
  pg_operator o, pg_namespace n
WHERE contype = 'f' AND conparentid = 0 AND convalidated AND conrelid IN (SELECT id FROM part)
  AND a.attrelid = conrelid AND a.attnum = here AND f.attrelid = confrelid AND f.attnum = there
  AND o.oid = op AND n.oid = oprnamespace
GROUP BY c.oid, conrelid, confrelid ORDER BY confrelid = conrelid, c.oid;
SQL
) && {
  pg_dump -h 127.0.0.1 -U "$ROLE" --section=pre-data --section=data --table-and-children="$TABLE" "$FROM" &&
    printf '%s\\n' "\\\\restrict $K" "$GONE" "\\\\unrestrict $K" &&
    pg_dump -h 127.0.0.1 -U "$ROLE" --section=post-data --table-and-children="$TABLE" "$FROM" ||
    printf '\\n%s\\n' '\\.' 'The dump failed.'
} | psql -X -q -o /dev/null -h 127.0.0.1 -U "$ROLE" -d "$TO" -v ON_ERROR_STOP=1 --single-transaction &&
  echo "$TABLE is back." || echo 'Nothing was changed.'`,
    effect: "changes",
    note: "The table of the command before. A row that names something which is not in the database any more, such as an order of a deleted customer, stays in the copy. All others come back, with everything that belongs to the table.",
  },
  {
    id: "table-links",
    group: "restore",
    title: "What went with the table?",
    text: `LINKS=$(${plainStrings} \\
  psql -X -q -At -h 127.0.0.1 -U "$ROLE" -d "$FROM" -v ON_ERROR_STOP=1 -v name="$TABLE" <<'SQL'
SELECT :'name'::pg_catalog.regclass::pg_catalog.oid AS id \\gset
SET search_path = '';
SELECT format('ALTER TABLE %s ADD CONSTRAINT %I %s;', conrelid::regclass, conname, pg_get_constraintdef(oid))
FROM pg_constraint WHERE contype = 'f' AND confrelid = :id AND conrelid <> confrelid AND conparentid = 0;
WITH RECURSIVE above (id) AS (
  SELECT :id::oid
  UNION
  SELECT r.ev_class FROM above JOIN pg_depend d ON d.refclassid = 'pg_class'::regclass AND d.refobjid = above.id
    AND d.classid = 'pg_rewrite'::regclass JOIN pg_rewrite r ON r.oid = d.objid
)
SELECT format('CREATE %s %s AS%s', CASE relkind WHEN 'm' THEN 'MATERIALIZED VIEW' ELSE 'VIEW' END, oid::regclass, pg_get_viewdef(oid))
FROM pg_class WHERE oid IN (SELECT id FROM above) AND relkind IN ('v', 'm') ORDER BY oid;
SQL
) || LINKS=
[ -z "$LINKS" ] || printf '%s\\n' "$LINKS"`,
    note: "Shows the SQL of the foreign keys of other tables that point to it, and of the views that read it. DROP TABLE with CASCADE removes them too. No line means that there is nothing. It changes nothing.",
  },
  {
    id: "table-links-add",
    group: "restore",
    title: "Bring back what went with the table",
    text: `${restrictKey}
[ -n "$LINKS" ] && printf '%s\\n' "\\\\restrict $K" "$LINKS" "\\\\unrestrict $K" |
  ${plainStrings} \\
  psql -X -q -h 127.0.0.1 -U "$ROLE" -d "$TO" -v ON_ERROR_STOP=1 --single-transaction &&
  echo 'They are back.' || echo 'Nothing was changed.'`,
    effect: "changes",
    note: "Runs exactly the SQL that the command before showed. If a row points to one that is not in the table any more, the message names it and nothing is changed.",
  },

  {
    id: "restore-part-find",
    group: "restore",
    title: "Find one thing in the backup of a database",
    text: `"$PG/pg_restore" --list "$DUMP" | grep -iF -- 'NAME'`,
    note: "NAME is what the page names, such as audit_ddl. You need the first number of the line that fits.",
  },
  {
    id: "restore-part-show",
    group: "restore",
    title: "Show the SQL of one thing in the backup",
    text: `PART=NUMBER\npart() { "$PG/pg_restore" --use-list=<(echo "$PART;") --file=- "$DUMP"; }\npart`,
    note: "NUMBER is the first number of the line from “Find one thing in the backup of a database”. It changes nothing yet.",
  },
  {
    id: "restore-part-add",
    group: "restore",
    title: "Add one thing from the backup to the database",
    text: `unset INTO
INTO=DATABASE
part | PGDATABASE="\${INTO:?}" sql --single-transaction`,
    effect: "changes",
    note: "DATABASE is where it goes: the database in use, or the copy that you restored beside it. Put the name in quotes when it has a space. The SQL that you have just read runs there with every right. After an error nothing is changed.",
  },
  {
    id: "restore-part-own",
    group: "restore",
    title: "Show the settings of a database in the backup",
    text: `"$PG/pg_restore" --create --use-list=<("$PG/pg_restore" --create --list "$DUMP" | grep -iE ' (acl|comment) - database ') --file=- "$DUMP"`,
    note: "Shows the database itself, with its settings, its comment, and the rights on it. Copy only the lines that you need, and run them in psql as administrator.",
  },
  {
    id: "strings-on",
    group: "restore",
    title: "Let a database read a backslash as PostgreSQL 19 does",
    text: `runuser -u postgres -- psql -v name=DATABASE <<<'ALTER DATABASE :"name" SET standard_conforming_strings = on'`,
    effect: "changes",
    note: "DATABASE is its name, in single quotes when it has a space. New connections have the setting, on port 6432 after PgBouncer was restarted. With off instead of on it is as before.",
  },
  {
    id: "strings-user",
    group: "restore",
    title: "Take the same setting away from a user",
    text: `runuser -u postgres -- psql -v name=DATABASE -v user=USER <<<'ALTER ROLE :"user" RESET standard_conforming_strings; ALTER ROLE :"user" IN DATABASE :"name" RESET standard_conforming_strings'`,
    effect: "changes",
    note: "Only when the user still has it off after the command before. DATABASE is the same name as there, and USER is the one your application signs in with.",
  },
  {
    id: "restore-subscription-drop",
    group: "restore",
    title: "Remove a subscription from a kept database",
    text: `runuser -u postgres -- psql -v name=NAME DATABASE <<<'DROP SUBSCRIPTION :"name"'`,
    effect: "changes",
    note: "NAME is the subscription and DATABASE the kept database, as the page names them. If the other server does not answer, open psql as administrator, go to the kept database, and type ALTER SUBSCRIPTION … DISABLE and ALTER SUBSCRIPTION … SET (slot_name = NONE) before DROP SUBSCRIPTION.",
  },

  /* --------------------------------------------------- Restore by hand */
  {
    id: "restore-choose",
    group: "by-hand",
    title: "Choose the newest backup",
    text: 'BACKUPS=/var/lib/redgres/backups\nID=$(python3 -c \'import json,sys; print(json.load(open(sys.argv[1]))["backup_set_id"])\' "$BACKUPS/current.json")\nSET=$BACKUPS/sets/$ID\nPG=/usr/lib/postgresql/$(pg_lsclusters --no-header | awk \'$2 == "main" { print $1; exit }\')/bin\nexport PGOPTIONS=\'-c role=none -c local_preload_libraries= -c quote_all_identifiers=off -c default_transaction_read_only=off -c statement_timeout=0 -c lock_timeout=0 -c transaction_timeout=0 -c idle_session_timeout=0 -c idle_in_transaction_session_timeout=0 -c array_nulls=on -c restrict_nonsystem_relation_kind=\'\necho "$SET"',
    note: "Only remembers where things are, for the commands that follow. SET is the folder of the backup. Run them all in the same shell. For an older backup, change SET.",
  },
  {
    id: "restore-check",
    group: "by-hand",
    title: "Check that the files are whole",
    text: '(cd "$SET" && python3 -c \'import json\nfor a in json.load(open("manifest.json"))["artifacts"]: print(a["sha256"] + "  " + a["path"])\' | sha256sum -c)',
    note: "Every line must end in OK. SET comes from “Choose the newest backup”.",
  },
  {
    id: "restore-contents",
    group: "by-hand",
    title: "Show which file holds which database",
    text: 'python3 -c \'import json,sys\nm = json.load(open(sys.argv[1]))\nprint(m["completed_at"], "restore test:", m["restore"]["outcome"])\nfor a in m["artifacts"]: print(a["path"], a["kind"], a["name"])\' "$SET/manifest.json"',
    note: "SET comes from “Choose the newest backup”.",
  },
  {
    id: "restore-name",
    group: "by-hand",
    title: "Name the file of the database",
    text: `DUMP=$SET/FILE
DB=$("$PG/pg_restore" --list "$DUMP" | sed -n 's/^; *dbname: //p')
export PG
sql() { PGOPTIONS="$PGOPTIONS -c search_path=pg_catalog" runuser -u postgres -- "$PG/psql" -X -v ON_ERROR_STOP=1 "$@"; }
alone() {
  sql -qAt -v db="$DB" "$@" -c 'DO $do$ BEGIN
    PERFORM pg_terminate_backend(pid) FROM pg_locks
    WHERE locktype = $$advisory$$ AND objid = 8989 AND pid <> pg_backend_pid();
    PERFORM pg_advisory_lock(8989);
  END $do$' -f -
}
reopen() {
  sql -qAt -v db="$DB" <<'SQL' && echo "Nothing was changed."
SELECT format('ALTER DATABASE %I ALLOW_CONNECTIONS true', datname) FROM pg_database
WHERE datname = :'db'::name AND NOT datallowconn \\gexec
SQL
  false
}
cd /
echo "The database is called: $DB"`,
    note: "FILE is the file from the list before, such as postgres-0003.dump. The last line says which database it holds. The commands that follow need all of this in the same shell.",
  },
  {
    id: "restore-extensions",
    group: "by-hand",
    title: "Look which extensions are missing here",
    text: `"$PG/pg_restore" --list "$DUMP" | sed -nE 's/^[0-9]+; [0-9]+ [0-9]+ EXTENSION - (.*[^ ]) *$/\\1/p' | while read -r NAME; do\n  sql -At -v name="$NAME" <<<"SELECT 'missing: ' || :'name' WHERE NOT EXISTS (SELECT FROM pg_available_extensions WHERE name = :'name')"\ndone`,
    note: "No line means that all are here. When you have installed the missing ones and the console runs, try the page Backup and restore again first.",
  },
  {
    id: "extension-package",
    group: "by-hand",
    title: "Find the package of an extension",
    text: `EXT=NAME\nV=$(pg_lsclusters --no-header | awk '$2 == "main" { print $1; exit }')\napt-cache search "$EXT" | grep -E "^postgresql-(.*-)?$V[- ]" | grep -v -- '-dbgsym '`,
    note: "NAME is the extension, such as postgis. Install what fits, such as apt-get install postgresql-19-postgis-3. If nothing appears, try a part of the name.",
  },
  {
    id: "restore-move-aside",
    group: "by-hand",
    title: "Put the damaged database aside",
    text: `alone <<'SQL' || reopen
-- What an interrupted DROP DATABASE left behind. PostgreSQL allows nothing else with it.
SELECT format('DROP DATABASE %I', datname) FROM pg_database
WHERE datname = :'db'::name AND datconnlimit = -2 \\gexec
SELECT count(*) = 1 AS here,
  substr((repeat('x', 23) || :'db')::name::text, 24) || to_char(now(), '"_before_"YYYYMMDD_HH24MISS') AS aside
FROM pg_database WHERE datname = :'db'::name \\gset
\\if :here
ALTER DATABASE :"db" ALLOW_CONNECTIONS false;
SELECT count(pg_terminate_backend(pid)) AS ended FROM pg_stat_activity WHERE datname = :'db'::name \\gset
ALTER DATABASE :"db" RENAME TO :"aside";
\\echo :db is now called :aside
\\else
\\echo :db is not there, so nothing has to be put aside.
\\endif
SQL`,
    effect: "stops",
    note: "Ends all connections to this database, closes it and gives it a name with the date and time, such as shop_before_20261226_143205. A long name is shortened. If that does not work, the database stays as it was.",
  },
  {
    id: "restore-database",
    group: "by-hand",
    title: "Restore the database",
    text: `alone 3<"$DUMP" <<'SQL' || echo "If $DB is there now, put it aside before you restore again."
SELECT count(*) = 1 AS here FROM pg_database WHERE datname = :'db'::name \\gset
\\if :here
\\echo :db is still there. Put it aside first. Nothing was changed.
\\else
\\! PGOPTIONS="$PGOPTIONS -c temp_file_limit=-1" "$PG/pg_restore" --create --exit-on-error --dbname=template1 <&3
\\if :SHELL_ERROR
SET client_min_messages = warning;
DROP DATABASE IF EXISTS :"db" WITH (FORCE);
\\echo Nothing was restored.
\\else
\\echo :db is restored.
\\endif
\\endif
SQL`,
    effect: "changes",
    note: "Creates the database again with its data, its owner and its rights. After an error it deletes what it had begun, and nothing else.",
  },
  {
    id: "restore-role",
    group: "by-hand",
    title: "Bring back a missing user",
    text: `unset ROLE
ROLE=PROJECT_USER
{
  grep -E "^((CREATE|ALTER) ROLE \\"?$ROLE\\"?[ ;]|GRANT (\\"?$ROLE\\"? TO |[^ ]+ TO \\"?$ROLE\\"?[ ;]))" "$SET/postgres-globals.sql" ||
    echo '\\echo This backup does not have this user.'
} | sql -q`,
    effect: "changes",
    note: "Only if the restore said that a role does not exist. PROJECT_USER is that role.",
  },
  {
    id: "restore-role-opened",
    group: "by-hand",
    title: "Bring back a missing user, from an opened file",
    text: 'unset ROLE\nROLE=PROJECT_USER\nsql -v role="$ROLE" <<\'SQL\'\nCREATE ROLE :"role" LOGIN CONNECTION LIMIT 20;\nGRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE;\nSQL',
    effect: "changes",
    note: "The same for a file that you opened on the page Backup and restore, because such a file does not hold the list that the command before reads. PROJECT_USER is the missing role. It has no password until you choose Rotate on the database.",
  },
  {
    id: "restore-copies",
    group: "by-hand",
    title: "List what was put aside",
    text: `sql <<'SQL'
SELECT datname AS name, pg_size_pretty(pg_database_size(oid)) AS size,
  (pg_stat_file('base/' || oid || '/PG_VERSION', true)).modification::timestamp(0) AS made
FROM pg_database WHERE datname ~ '_before_[0-9]{8}_[0-9]{6}$' ORDER BY datname;
SQL`,
    note: "The name says when a database was put aside, and “made” when it was created. The copies of the page Backup and restore are on that page.",
  },
  {
    id: "restore-put-back",
    group: "by-hand",
    title: "Put the database from before back",
    text: `unset OLD
OLD=NAME
alone -v old="$OLD" <<'SQL' || reopen
SELECT format('DROP DATABASE %I', datname) FROM pg_database
WHERE datname = :'db'::name AND datconnlimit = -2 \\gexec
SELECT substr((repeat('x', 23) || :'db')::name::text, 24) || '_before_' AS begins \\gset
SELECT count(*) FILTER (WHERE datname = :'db'::name) = 1 AS here,
  count(*) FILTER (WHERE datname = :'old'::name AND starts_with(datname, :'begins')
    AND datname ~ '_before_[0-9]{8}_[0-9]{6}$') = 1 AS found,
  :'begins' || to_char(now(), 'YYYYMMDD_HH24MISS') AS aside
FROM pg_database \\gset
\\if :found
ALTER DATABASE :"old" ALLOW_CONNECTIONS false;
\\if :here
ALTER DATABASE :"db" ALLOW_CONNECTIONS false;
\\endif
SELECT count(pg_terminate_backend(pid)) AS ended FROM pg_stat_activity
WHERE datname IN (:'db'::name, :'old'::name) \\gset
BEGIN;
\\if :here
ALTER DATABASE :"db" RENAME TO :"aside";
\\endif
ALTER DATABASE :"old" RENAME TO :"db";
ALTER DATABASE :"db" ALLOW_CONNECTIONS true;
COMMIT;
\\echo :old is called :db again.
\\if :here
\\echo What had this name until now is called :aside
\\endif
\\else
\\echo :old is no copy of :db that is in the list, so nothing was changed.
\\endif
SQL`,
    effect: "stops",
    note: "NAME is the one from the list, in quotes when it has a space. It gets the name of the database again, and applications can use it. What has that name now is put aside. Nothing is deleted.",
  },
  {
    id: "restore-look",
    group: "by-hand",
    title: "Look into a copy",
    text: `unset COPY
COPY=NAME
look() { PGDATABASE="$COPY" PGOPTIONS="$PGOPTIONS -c default_transaction_read_only=on" runuser -u postgres -- "$PG/psql" -X; }
ASK="SELECT coalesce((SELECT datallowconn::text FROM pg_database WHERE datname = :'db'::name), 'none')"
case "$(sql -At -v db="$COPY" <<<"$ASK")" in
false)
  sql -q -v db="$COPY" <<<'ALTER DATABASE :"db" ALLOW_CONNECTIONS true'
  look
  sql -q -v db="$COPY" <<<'ALTER DATABASE :"db" ALLOW_CONNECTIONS false' ;;
true) look ;;
none) echo "There is no database $COPY."; false ;;
*) false ;;
esac`,
    note: "NAME is the one from the list, in quotes when it has a space. It opens the copy and starts psql in it, where nothing can be changed. Leave with \\q.",
  },
  {
    id: "restore-delete-old",
    group: "by-hand",
    title: "Delete a copy",
    text: `unset COPY
COPY=NAME
sql -qAt -v db="$COPY" <<'SQL'
SELECT count(*) = 1 AS found FROM pg_database
WHERE datname = :'db'::name AND datname ~ '_before_[0-9]{8}_[0-9]{6}$' \\gset
\\if :found
SELECT format('ALTER DATABASE %I IS_TEMPLATE false', datname) FROM pg_database
WHERE datname = :'db'::name AND datistemplate \\gexec
DROP DATABASE :"db" WITH (FORCE);
\\echo :db is deleted.
\\else
\\echo :db is not in the list, so nothing was deleted.
\\endif
SQL`,
    effect: "changes",
    note: "NAME is the one from the list, in quotes when it has a space. Deletes it for good, and nothing that is not in the list.",
  },
  {
    id: "restore-redis-prepare",
    group: "by-hand",
    title: "Put the Redis files of the backup in place",
    text: 'COMPOSE="docker compose -f /etc/redgres/redis-compose.yml"\nDATA=/var/lib/redgres/redis/data\n$COMPOSE down\nmv "$DATA" "$DATA.before-restore"\ninstall -d -o 999 -g 999 -m 0750 "$DATA"\ninstall -o 999 -g 999 -m 0600 "$SET/redis.rdb" "$DATA/dump.rdb"\n{ grep \'^user default \' "$DATA.before-restore/users.acl"\n  sed \'/^user default /d\' "$SET/redis-users.acl"; } |\n  install -o 999 -g 999 -m 0600 /dev/stdin "$DATA/users.acl"',
    effect: "stops",
    note: "Redis stops until you have done the next two commands. The present data is kept in data.before-restore.",
  },
  {
    id: "restore-redis-load",
    group: "by-hand",
    title: "Load the Redis data",
    text: "$COMPOSE run --rm --detach --name redgres-redis-load redis redis-server --dir /data --appendonly no --save ''\nload() { docker exec redgres-redis-load redis-cli \"$@\"; }\nuntil load INFO persistence | grep -q '^loading:0'; do sleep 1; done\nload DBSIZE\nload CONFIG SET appendonly yes\nuntil load INFO persistence | grep -q '^aof_rewrite_in_progress:0' &&\n      load INFO persistence | grep -q '^aof_rewrite_scheduled:0'; do sleep 1; done\nload INFO persistence | grep '^aof_last_bgrewrite_status:ok'",
    effect: "changes",
    note: "The last line must be aof_last_bgrewrite_status:ok. If it is missing, stop here and keep data.before-restore.",
  },
  {
    id: "restore-redis-start",
    group: "by-hand",
    title: "Start Redis with the restored data",
    text: "docker stop redgres-redis-load\n$COMPOSE up --detach",
    effect: "changes",
    note: "Starts the normal Redis again. Warnings about orphan containers and a network in use are normal.",
  },
  {
    id: "restore-console",
    group: "by-hand",
    title: "Restore the state of the console",
    text: 'DB_FILE=/var/lib/redgres/redgres.db\nsystemctl stop redgres\nfor f in "$DB_FILE" "$DB_FILE-wal" "$DB_FILE-shm"; do [ ! -e "$f" ] || mv "$f" "$f.before-restore"; done\ninstall -o redgres -g redgres -m 0600 "$SET/redgres.sqlite" "$DB_FILE"\nsystemctl start redgres',
    effect: "stops",
    note: "Restarts the console and brings back its owner account and audit list. The Redgres password is then the one from the day of the backup.",
  },

  /* ------------------------------------------- Domain and certificates */
  {
    id: "tunnel-status",
    group: "domain",
    title: "Is the Cloudflare Tunnel running?",
    text: "systemctl status cloudflared-redgres.service --no-pager",
    note: "It exists on a full installation and runs after a domain was connected.",
  },
  {
    id: "tunnel-restart",
    group: "domain",
    title: "Restart the Cloudflare Tunnel",
    text: "systemctl restart cloudflared-redgres.service",
    effect: "stops",
    note: "The console, pgAdmin and Redis Insight are away on your domain for some seconds. Databases go on.",
  },
  {
    id: "domain-lookup",
    group: "domain",
    title: "Where does a name point to?",
    text: "getent ahosts HOSTNAME",
    note: "HOSTNAME is a name such as db.example.com. No output means that the name does not exist yet.",
  },
  {
    id: "domain-console-answer",
    group: "domain",
    title: "Does the console answer on its domain?",
    text: "curl -sS -o /dev/null -w '%{http_code}\\n' https://HOSTNAME/",
    note: "HOSTNAME is the name of the console. 302 is right: Cloudflare Access asks for a sign-in.",
  },
  {
    id: "certificates-list",
    group: "domain",
    title: "List the certificates and their last day",
    text: "certbot certificates",
  },
  {
    id: "certificate-postgres",
    group: "domain",
    title: "Which certificate does PostgreSQL show?",
    text: "openssl s_client -starttls postgres -connect 127.0.0.1:5432 </dev/null 2>/dev/null | openssl x509 -noout -subject -enddate",
    note: "notAfter is the last day it is valid.",
  },
  {
    id: "certificate-pgbouncer",
    group: "domain",
    title: "Which certificate does PgBouncer show?",
    text: "openssl s_client -starttls postgres -connect 127.0.0.1:6432 </dev/null 2>/dev/null | openssl x509 -noout -subject -enddate",
  },
  {
    id: "certificate-timer",
    group: "domain",
    title: "When are the certificates checked next?",
    text: "systemctl list-timers redgres-tls-issue.timer certbot.timer --no-pager",
    note: "redgres-tls-issue.timer looks every hour whether the certificate has to be renewed or brought to PostgreSQL and PgBouncer.",
  },
  {
    id: "certificate-renew-test",
    group: "domain",
    title: "Test the renewal",
    text: "certbot renew --dry-run",
    effect: "changes",
    note: "Asks Let's Encrypt for a test certificate and writes a DNS record for a moment. Your certificate stays as it is.",
  },

  /* ------------------------------------------------ Network and firewall */
  {
    id: "ports-list",
    group: "network",
    title: "Which ports are open, and for whom?",
    text: "ss -lntp",
    note: "127.0.0.1 in front of a port means only from this server. 0.0.0.0, * or [::] means from everywhere the firewall allows.",
  },
  {
    id: "ports-redgres",
    group: "network",
    title: "Show only the ports of Redgres",
    text: "ss -lntp | grep -E ':(8790|8989|5432|6432|6380|5050|5540|5052|5542) '",
    note: "At the ports of the console, 8790, 8989, 5050 and 5540, you see systemd, which holds them, and redgres while the console runs. Any other program there is not Redgres.",
  },
  {
    id: "ports-taken",
    group: "network",
    title: "Which program has the port of Redis, PostgreSQL or PgBouncer?",
    text: "ss -lntpe | grep -E ':(6380|5432|6432) '",
    note: "The port of Redis belongs to docker-proxy or dockerd, 5432 to postgres and 6432 to pgbouncer. Another program stands there with its number (pid), and behind cgroup often its service.",
  },
  {
    id: "firewall-status",
    group: "network",
    title: "Is the firewall on, and what does it allow?",
    text: "ufw status verbose",
    note: "“Status: inactive” means that it blocks nothing. “command not found” means that UFW is not installed.",
  },
  {
    id: "firewall-numbered",
    group: "network",
    title: "List the firewall rules with numbers",
    text: "ufw status numbered",
  },
  {
    id: "firewall-allow-ssh",
    group: "network",
    title: "Allow SSH",
    text: "ufw allow OpenSSH",
    effect: "changes",
    note: "Do this before you turn the firewall on, or you lock yourself out. If SSH uses another port than 22, allow that port instead.",
  },
  {
    id: "firewall-enable",
    group: "network",
    title: "Turn the firewall on",
    text: "ufw enable",
    effect: "stops",
    note: "Blocks every incoming connection that no rule allows. Allow SSH first.",
  },
  {
    id: "firewall-redgres-rules",
    group: "network",
    title: "Add the rules for PostgreSQL that Redgres makes",
    text: "systemctl start redgres-access.service",
    effect: "changes",
    note: "Lets in the computers that Settings names, and no others. Redgres does it by itself every hour.",
  },
  {
    id: "firewall-allow-from",
    group: "network",
    title: "Allow one address to reach one port",
    text: "ufw allow from ADDRESS to any port PORT proto tcp",
    effect: "changes",
    note: "ADDRESS is the IP address that may connect, PORT the number of the port.",
  },
  {
    id: "firewall-delete",
    group: "network",
    title: "Delete a firewall rule",
    text: "ufw delete NUMBER",
    effect: "changes",
    note: "NUMBER comes from the numbered list. The numbers move after each deletion, so list them again. Do not delete the rule for SSH.",
  },
  {
    id: "firewall-close-setup",
    group: "network",
    title: "Remove the firewall rule of the setup address",
    text: "/usr/libexec/redgres/bootstrap-ufw-remove.sh",
    effect: "changes",
    note: "Removes every rule for port 8989. Only needed if one is left after the setup address has closed.",
  },
  {
    id: "network-addresses",
    group: "network",
    title: "Which addresses does this server have?",
    text: "ip -brief address",
  },
  {
    id: "network-outside",
    group: "network",
    title: "Can this server reach the internet?",
    text: "curl -sS -o /dev/null -w '%{http_code}\\n' https://api.cloudflare.com/client/v4/ips",
    note: "200 is right.",
  },

  /* ---------------------------------------------- Updates and removal */
  {
    id: "update-redgres",
    group: "updates",
    title: "Update Redgres",
    text: `curl -fsSL ${raw}/upgrade.sh | bash`,
    effect: "stops",
    note: "Installs the newest release. The console is away for some seconds. Databases, settings and data stay.",
  },
  {
    id: "update-repair",
    group: "updates",
    title: "Install the same version again",
    text: `curl -fsSL ${raw}/upgrade.sh | bash -s -- --repair`,
    effect: "stops",
    note: "Repairs damaged program files. The console is away for some seconds. Settings and data stay.",
  },
  {
    id: "care-status",
    group: "updates",
    title: "Is the helper for updates and clean-up there?",
    text: "systemctl list-units --all --no-pager 'redgres-care*'",
    note: "“waiting” is right for the path and the timer. The service itself is inactive while it has nothing to do.",
  },
  {
    id: "care-start",
    group: "updates",
    title: "Start the helper for updates and clean-up",
    text: "systemctl enable --now redgres-care.path redgres-care.timer redgres-care.service",
    effect: "changes",
    note: "It waits for what the console asks for, and looks for updates once a day. It installs nothing by itself.",
  },
  {
    id: "care-last",
    group: "updates",
    title: "What did the console do last on this server?",
    text: "cat /var/lib/redgres-care/run.json",
    note: "The last update, clean-up or restart, and why it failed if it did.",
  },
  {
    id: "care-output",
    group: "updates",
    title: "Show what the last update or clean-up printed",
    text: "cat /var/lib/redgres-care/run.log",
  },
  {
    id: "releases-list",
    group: "updates",
    title: "Which versions are on this server?",
    text: "ls /opt/redgres/releases",
  },
  {
    id: "rollback",
    group: "updates",
    title: "Go back to an earlier version",
    text: '"$(readlink -f /opt/redgres/current)/installer/install.sh" rollback --non-interactive --to VERSION',
    effect: "stops",
    note: "Changes the program only and restarts the console. VERSION is a name from the list of versions. It does not check whether the old version can read the present state, so read the release notes first.",
  },
  {
    id: "install",
    group: "updates",
    title: "Install everything on a new server",
    text: `curl -fsSL ${raw}/install.sh | bash`,
    effect: "changes",
    note: "Installs PostgreSQL, PgBouncer, Redis and Redgres. It asks before it starts and ends with the link for your account. Run it over SSH on the new server, not here.",
    overSsh: true,
  },
  {
    id: "install-app",
    group: "updates",
    title: "Install only Redgres",
    text: `curl -fsSL ${raw}/install.sh | bash -s -- --app-only`,
    effect: "changes",
    note: "Installs the console without databases, or brings it back after it was removed. Databases that are there stay as they are. Run it over SSH.",
    overSsh: true,
  },
  {
    id: "remove-app",
    group: "updates",
    title: "Remove Redgres and keep the databases",
    text: `curl -fsSL ${raw}/uninstall.sh | bash -s -- --app-only`,
    effect: "stops",
    note: "Deletes the console. PostgreSQL, Redis, settings, state and the tunnel stay. It asks before it starts. Run it over SSH, not in the terminal of the console.",
    overSsh: true,
  },
  {
    id: "remove-everything",
    group: "updates",
    title: "Remove everything",
    text: `curl -fsSL ${raw}/uninstall.sh | bash`,
    effect: "stops",
    note: "Shows what is on the server, then asks: cancel, only the console, or everything. Everything means the databases Redgres installed, Redis, the backups on this server, the settings, the entries in Cloudflare, and the programs that came with Redgres. For that you type the name of the server. There is no way back. Run it over SSH.",
    overSsh: true,
  },
  {
    id: "remove-keep-remote",
    group: "updates",
    title: "Remove everything here, but nothing in Cloudflare",
    text: `curl -fsSL ${raw}/uninstall.sh | bash -s -- --keep-remote`,
    effect: "stops",
    note: "As above, but DNS records, tunnel and Access stay in your Cloudflare account. There is no way back. Run it over SSH.",
    overSsh: true,
  },

  /* ------------------------------------------- Sign-in and passwords */
  {
    id: "setup-link",
    group: "sign-in",
    title: "Get a new link to create the account",
    text: "/opt/redgres/current/redgres setup-link",
    effect: "changes",
    note: "Prints a link that works once, for 30 minutes. A link from before stops working. Only while there is no account, so run it over SSH.",
    overSsh: true,
  },
  {
    id: "owner-reset",
    group: "sign-in",
    title: "Get a new Redgres password",
    text: "/opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db",
    effect: "changes",
    note: "Prints a new password and your user name once, ends every session of the console and deletes every API key. The terminal, if it is on, gets it too. Write it down before you close the window.",
  },
  {
    id: "owner-set",
    group: "sign-in",
    title: "Set a Redgres password of your own",
    text: "/opt/redgres/current/redgres create-owner --replace --sqlite-path /var/lib/redgres/redgres.db",
    effect: "changes",
    note: "Asks twice for the new password, at least 15 characters, ends every session of the console and deletes every API key. The terminal, if it is on, gets it too.",
  },
  {
    id: "two-step-off",
    group: "sign-in",
    title: "Turn off the second step at sign-in",
    text: "/opt/redgres/current/redgres two-step off",
    effect: "changes",
    note: "For a lost phone without recovery codes. Your password alone signs in then. Turn it on again in Settings, with the new phone.",
  },
  {
    id: "two-step-status",
    group: "sign-in",
    title: "Does the sign-in ask for a code?",
    text: "/opt/redgres/current/redgres two-step status",
  },
  {
    id: "ssh-sign-ins",
    group: "sign-in",
    title: "Who signed in over SSH, and who tried?",
    text: "journalctl -t sshd -t sshd-session -n 100 --no-pager",
    note: "“Accepted” is a sign-in, “Failed password” an attempt. Attempts from strangers are normal on the internet.",
  },
  {
    id: "ssh-keys-list",
    group: "sign-in",
    title: "Which keys may sign in over SSH?",
    text: "ssh-keygen -lf ~/.ssh/authorized_keys",
    note: "The keys of the name you are signed in with; after sudo -i that is root. One line for each key. The name at its end is mostly that of the computer it was made on. “No such file” means that there is no key yet.",
  },
  {
    id: "ssh-passwords-now",
    group: "sign-in",
    title: "Does SSH accept passwords?",
    text: "sshd -T | grep -E '^(passwordauthentication|kbdinteractiveauthentication|permitrootlogin|pubkeyauthentication) '",
    note: "Shows what is in force, whichever file says so. The first two stand for passwords.",
  },
  {
    id: "ssh-passwords-who",
    group: "sign-in",
    title: "Which file decides whether SSH accepts passwords?",
    text: "grep -rniE '^ *(Include|Match|PasswordAuthentication|KbdInteractiveAuthentication)' /etc/ssh/sshd_config /etc/ssh/sshd_config.d",
    note: "The files in sshd_config.d are read by name, where the line Include stands. The first answer counts.",
  },
  {
    id: "ssh-passwords-close",
    group: "sign-in",
    title: "Close SSH to passwords",
    text: "printf '%s\\n' 'PasswordAuthentication no' 'KbdInteractiveAuthentication no' >/etc/ssh/sshd_config.d/00-keys-only.conf\nsshd -t && systemctl try-reload-or-restart ssh",
    effect: "changes",
    note: "Only after you signed in with a key in a second window, or you lock yourself out. The article “Close SSH to passwords” has the steps.",
  },
  {
    id: "ssh-passwords-open",
    group: "sign-in",
    title: "Let SSH accept passwords again",
    text: "rm /etc/ssh/sshd_config.d/00-keys-only.conf\nsystemctl try-reload-or-restart ssh",
    effect: "changes",
    note: "Takes back “Close SSH to passwords”. Everybody can try passwords again.",
  },
  {
    id: "sessions-list",
    group: "sign-in",
    title: "Who is signed in on the server now?",
    text: "loginctl list-sessions --no-pager",
  },
  {
    id: "root-password",
    group: "sign-in",
    title: "Change the password of root",
    text: "passwd",
    effect: "changes",
    note: "Changes the Linux password of this server. The Redgres password stays.",
  },

  /* ---------------------------------------------------------- Terminal */
  {
    id: "terminal-status",
    group: "terminal",
    title: "Is the terminal of the console on?",
    text: "/opt/redgres/current/redgres terminal status",
  },
  {
    id: "terminal-on",
    group: "terminal",
    title: "Turn the terminal on, or give it your present password",
    text: "/opt/redgres/current/redgres terminal on",
    effect: "changes",
    note: "Asks for your Redgres password. From then on it opens a root shell in the console, so whoever knows it and can reach the console has the whole server.",
    overSsh: true,
  },
  {
    id: "terminal-off",
    group: "terminal",
    title: "Turn the terminal off",
    text: "/opt/redgres/current/redgres terminal off",
    effect: "stops",
    note: "Ends the open shell. Your Redgres password then opens the console only. In the terminal of the console it ends the window you type in.",
  },
  {
    id: "terminal-units",
    group: "terminal",
    title: "Status of the terminal and log helpers",
    text: "systemctl list-units --all --no-pager 'redgres-terminal*' 'redgres-logs*'",
  },

  /* ----------------------------------------------------- Server health */
  {
    id: "health-disk",
    group: "health",
    title: "How full is the disk?",
    text: "df -h /",
    note: "Act when Use% is above 85. PostgreSQL stops when the disk is full.",
  },
  {
    id: "health-disk-inodes",
    group: "health",
    title: "Is there room for more files?",
    text: "df -i /",
    note: "A disk can have free space and still refuse new files when IUse% is 100.",
  },
  {
    id: "health-disk-large",
    group: "health",
    title: "What takes the space?",
    text: "du -xh --max-depth=2 /var | sort -h | tail -n 20",
    note: "The largest directories stand last.",
  },
  {
    id: "health-memory",
    group: "health",
    title: "How much memory is free?",
    text: "free -h",
    note: "Look at the column available, not at free. Linux uses spare memory for files.",
  },
  {
    id: "health-load",
    group: "health",
    title: "How busy is the server?",
    text: "uptime",
    note: "Three numbers: the load of the last 1, 5 and 15 minutes. Above the number of processors, work has to wait.",
  },
  {
    id: "health-processors",
    group: "health",
    title: "How many processors are there?",
    text: "nproc",
  },
  {
    id: "health-processes",
    group: "health",
    title: "Which programs use the most memory?",
    text: "ps aux --sort=-%mem | head -n 15",
  },
  {
    id: "health-processes-cpu",
    group: "health",
    title: "Which programs use the most processor time?",
    text: "ps aux --sort=-%cpu | head -n 15",
  },
  {
    id: "health-watch",
    group: "health",
    title: "Watch the busiest programs",
    text: "top",
    note: "Goes on until you press q. M sorts by memory, P by processor.",
  },
  {
    id: "health-waiting",
    group: "health",
    title: "Does the processor wait for the disk?",
    text: "vmstat 2 5",
    note: "Five lines in ten seconds. Do not count the first. wa is the share of time spent waiting for the disk, st what other servers on the same machine took, bi and bo what is read and written.",
  },
  {
    id: "health-network",
    group: "health",
    title: "How much went over the network?",
    text: "ip -s -h link",
    note: "RX is received, TX is sent, both since the server started.",
  },
  {
    id: "health-containers",
    group: "health",
    title: "What do the containers use?",
    text: "docker stats --no-stream",
  },
  {
    id: "health-oom",
    group: "health",
    title: "Did Linux end a program because memory ran out?",
    text: "journalctl -k -g 'out of memory|oom-kill' -n 50 --no-pager",
    note: "Empty is good.",
  },
  {
    id: "health-time",
    group: "health",
    title: "Is the clock right?",
    text: "timedatectl",
    note: "“System clock synchronized: yes” is right.",
  },
  {
    id: "health-system",
    group: "health",
    title: "Which system is this?",
    text: "cat /etc/os-release",
  },
  {
    id: "health-updates-look",
    group: "health",
    title: "Look for new updates",
    text: "apt-get update",
    effect: "changes",
    note: "Refreshes the list of packages. It installs nothing.",
  },
  {
    id: "health-updates-list",
    group: "health",
    title: "Which updates are waiting?",
    text: "apt list --upgradable",
  },
  {
    id: "health-updates-install",
    group: "health",
    title: "Install the updates of the system",
    text: "apt-get upgrade",
    effect: "stops",
    note: "Can restart PostgreSQL, PgBouncer and Docker, so applications lose their connections for a moment. It lists the packages and asks first. Make a backup before.",
  },
  {
    id: "health-updates-security",
    group: "health",
    title: "Install only the security updates",
    text: "unattended-upgrade -v",
    effect: "stops",
    note: "Installs without a question. Services that use an updated library can restart, PostgreSQL too. PostgreSQL itself and Docker come from other places and are not among them.",
  },
  {
    id: "health-packages-clean",
    group: "health",
    title: "Delete downloaded packages",
    text: "apt-get clean",
    effect: "changes",
    note: "Deletes the installation files of packages. What is installed stays, and the system downloads a file again if it needs it.",
  },
  {
    id: "health-packages-repair",
    group: "health",
    title: "Finish an installation that was cut off",
    text: "dpkg --configure -a",
    effect: "stops",
    note: "Sets up packages that were unpacked and not finished. If PostgreSQL, PgBouncer or Docker is among them, it restarts. With nothing to do it prints nothing.",
  },
  {
    id: "health-packages-unused",
    group: "health",
    title: "Remove packages that nothing needs any more",
    text: "apt-get autoremove",
    effect: "changes",
    note: "Old kernels are among them, never the running one. It lists the packages and asks first. Answer n if the list names PostgreSQL, PgBouncer or Docker.",
  },
  {
    id: "health-images-list",
    group: "health",
    title: "List the images that Docker keeps",
    text: "docker image ls",
    note: "Redis, pgAdmin and Redis Insight run from images. After an upgrade of Redgres the old ones are still there.",
  },
  {
    id: "health-image-delete",
    group: "health",
    title: "Delete one old image",
    text: "docker image rm IMAGE_ID",
    effect: "changes",
    note: "IMAGE_ID stands in the list of images. Docker refuses one that a container uses.",
  },
  {
    id: "health-crashes",
    group: "health",
    title: "Which programs crashed?",
    text: "ls -lh /var/crash",
    note: "One file for each. Empty is good.",
  },
  {
    id: "health-crashes-delete",
    group: "health",
    title: "Delete the reports of crashed programs",
    text: "rm -f /var/crash/*.crash",
    effect: "changes",
    note: "Read them first, if a program of yours is among them.",
  },
  {
    id: "health-restart-needed",
    group: "health",
    title: "Does the server need a restart?",
    text: "cat /var/run/reboot-required 2>/dev/null || echo 'No restart needed'",
    note: "Debian says this only if unattended-upgrades is installed. Without it, restart after an update of linux-image.",
  },
  {
    id: "health-reboot",
    group: "health",
    title: "Restart the server",
    text: "systemctl reboot",
    effect: "stops",
    note: "Everything is away for a minute or more. All services start again by themselves, except containers you stopped by hand.",
  },

  /* ------------------------------------------------ Files and settings */
  {
    id: "files-config",
    group: "files",
    title: "List the settings files",
    text: "ls -l /etc/redgres",
  },
  {
    id: "files-env-show",
    group: "files",
    title: "Show the settings of Redgres",
    text: "cat /etc/redgres/redgres.env",
    note: "Holds addresses and paths, not passwords. Keep it private all the same.",
  },
  {
    id: "files-env-save",
    group: "files",
    title: "Keep a copy of the settings before you change them",
    text: "cp -a /etc/redgres/redgres.env /root/redgres.env.before",
    effect: "changes",
    note: "Writes a copy in /root. An older copy of this name is overwritten.",
  },
  {
    id: "files-env-edit",
    group: "files",
    title: "Edit the settings of Redgres",
    text: "editor /etc/redgres/redgres.env",
    effect: "changes",
    note: "Opens a text editor, nano unless you chose another. In nano, Ctrl+O and Enter save, Ctrl+X leaves. Restart the console afterwards.",
  },
  {
    id: "files-env-restore",
    group: "files",
    title: "Put the old settings back",
    text: "cp -a /root/redgres.env.before /etc/redgres/redgres.env\nsystemctl restart redgres.service",
    effect: "changes",
    note: "Replaces the settings with the copy you kept, and restarts the console.",
  },
  {
    id: "files-public-host",
    group: "files",
    title: "Set the host in the connection URLs yourself",
    text: "sed -i -E '/^REDGRES_POSTGRES_(PUBLIC_HOST|DIRECT_PORT)=/d' /etc/redgres/redgres.env\nprintf '%s\\n' REDGRES_POSTGRES_PUBLIC_HOST=HOSTNAME REDGRES_POSTGRES_DIRECT_PORT=5432 >> /etc/redgres/redgres.env\nsystemctl restart redgres.service",
    effect: "changes",
    note: "Changes two settings and restarts the console. HOSTNAME is the name or address other computers use for this server. It stands in the URLs in place of the one Redgres knows. This opens no port.",
  },
  {
    id: "files-secrets-copy",
    group: "files",
    title: "Pack the settings and keys that no backup holds",
    text: "(umask 077; tar -czf /root/redgres-settings.tar.gz -C /etc redgres)",
    effect: "changes",
    note: "Writes a file with passwords and the vault key that only root can read. Take it to a safe place away from this server, then delete it here.",
  },
  {
    id: "files-secrets-delete",
    group: "files",
    title: "Delete the packed settings",
    text: "rm /root/redgres-settings.tar.gz",
    effect: "changes",
    note: "Deletes the file from this server. Check first that your copy opens.",
  },
  {
    id: "files-postgres",
    group: "files",
    title: "Show the PostgreSQL settings Redgres wrote",
    text: "tail -n +1 /etc/postgresql/*/main/conf.d/redgres-*.conf",
  },
  {
    id: "files-pgbouncer",
    group: "files",
    title: "Show the settings of PgBouncer",
    text: "cat /etc/pgbouncer/pgbouncer.ini",
  },
  {
    id: "files-redis",
    group: "files",
    title: "Show the settings of Redis",
    text: "cat /etc/redgres/redis.conf",
  },
  {
    id: "files-state-size",
    group: "files",
    title: "How big are the data of Redgres and Redis?",
    text: "du -sh /var/lib/redgres/*",
  },
];

const commands: Record<ServerSystem, readonly ServerCommand[]> = {
  debian: debianCommands,
  rhel: [...debianCommands.map((command) => ({ ...command, ...rhelCommands[command.id] })), firewallLog, extensionSource],
};

export function commandsFor(system: ServerSystem): readonly ServerCommand[] {
  return commands[system];
}

export function lookupCommand(id: string, system: ServerSystem): ServerCommand | undefined {
  return commands[system].find((command) => command.id === id);
}

/** Words anywhere in the title, the text or the note, in any order. */
export function filterCommands(query: string, system: ServerSystem): readonly ServerCommand[] {
  const serverCommands = commands[system];
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) {
    return serverCommands;
  }
  return serverCommands.filter((command) => {
    const text = `${command.title}\n${command.text}\n${command.note ?? ""}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
}
