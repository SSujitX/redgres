import type { ServerCommand } from "./commands";

/** firewalld writes nothing about what it blocks until it is told to. UFW does by itself. */
export const firewallLog: ServerCommand = {
  id: "firewall-log",
  group: "network",
  title: "Log what the firewall blocks",
  text: "firewall-cmd --set-log-denied=unicast",
  effect: "changes",
  note: "Stays on after a restart. From then on the log Firewall has lines.",
};

/** AlmaLinux 9 has this package source turned off, and PostGIS needs one library from it. Ubuntu and Debian have no such source. */
export const extensionSource: ServerCommand = {
  id: "extension-crb",
  group: "postgres",
  title: "Turn on the package source CRB",
  text: "dnf install dnf-plugins-core\ndnf config-manager --set-enabled crb",
  effect: "changes",
  note: "For AlmaLinux 9. AlmaLinux 10 has it turned on already. The first line installs the program of the second if it is missing, and asks first. The source stays on from then on, and the updates look into it too.",
};

/** What is typed on AlmaLinux in place of the command with the same id. */
export const rhelCommands: Readonly<Record<string, Partial<Pick<ServerCommand, "title" | "text" | "note" | "effect">>>> = {
  "services-list": {
    text: "systemctl list-units --all --no-pager 'redgres*' 'cloudflared-redgres*' 'postgresql-*' 'pgbouncer*' 'docker.service'",
  },
  "timers-list": {
    note: "redgres-backup.timer looks every half hour whether a backup is due, and redgres-tls-issue.timer every hour after the certificate of your domain. certbot-renew.timer renews certificates too.",
  },
  "logs-certificates": {
    text: "journalctl -u redgres-tls-issue.service -u certbot-renew.service -n 100 --no-pager",
  },
  "logs-firewall": {
    text: "journalctl -k -g '_(DROP|REJECT): ' -n 50 --no-pager",
    note: "Empty until you turn on “Log what the firewall blocks”.",
  },
  "logs-packages": {
    text: "tail -n 100 /var/log/dnf.rpm.log",
  },
  "postgres-clusters": {
    text: "systemctl list-units --all --no-pager 'postgresql-*.service'",
    note: "The number in the name is the version, 17, 18 or 19. “active” is good.",
  },
  "postgres-ready": {
    text: "/usr/pgsql-MAJOR/bin/pg_isready -h 127.0.0.1 -p 5432",
    note: "MAJOR is 17, 18 or 19, the version that you installed.",
  },
  "postgres-status": {
    text: "systemctl status 'postgresql-*.service' --no-pager",
  },
  "postgres-restart": {
    text: "systemctl restart 'postgresql-*.service'",
  },
  "postgres-start": {
    text: "systemctl start postgresql-MAJOR",
    note: "Starts PostgreSQL after it was stopped or failed. MAJOR is 17, 18 or 19, the version that you installed.",
  },
  "postgres-reload": {
    text: "systemctl reload 'postgresql-*.service'",
  },
  "backup-offhost-restic": {
    text: "dnf install epel-release\ndnf install restic",
    note: "Installs a program that encrypts a copy and sends it to another server. It comes from EPEL, a collection of more packages for AlmaLinux.",
  },
  "backup-file-age": {
    text: "dnf install epel-release\ndnf install age",
    note: "Installs age. It opens a downloaded backup on any computer, also without Redgres. It comes from EPEL, a collection of more packages for AlmaLinux.",
  },
  "restore-choose": {
    text: "BACKUPS=/var/lib/redgres/backups\nID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[\"backup_set_id\"])' \"$BACKUPS/current.json\")\nSET=$BACKUPS/sets/$ID\nPG=/usr/pgsql-$(sed -n 's|^postgres_cluster=\\([0-9]*\\)/.*|\\1|p' /etc/redgres/tls-targets)/bin\nexport PGOPTIONS='-c role=none -c local_preload_libraries= -c quote_all_identifiers=off -c default_transaction_read_only=off -c statement_timeout=0 -c lock_timeout=0 -c transaction_timeout=0 -c idle_session_timeout=0 -c idle_in_transaction_session_timeout=0 -c array_nulls=on -c restrict_nonsystem_relation_kind='\necho \"$SET\"",
  },
  "extension-package": {
    text: `EXT=NAME\nV=$(sed -n 's|^postgres_cluster=\\([0-9]*\\)/.*|\\1|p' /etc/redgres/tls-targets)\ndnf -q search "$EXT" | grep -E "^postgresql$V-|_$V\\."`,
    note: "NAME is the extension, such as postgis. Install what fits, such as dnf install postgis37_19. On AlmaLinux 9 PostGIS needs one library from the source CRB, which is off there: write dnf --enablerepo=crb install postgis37_19. If nothing appears, try a part of the name.",
  },
  "certificate-timer": {
    text: "systemctl list-timers redgres-tls-issue.timer certbot-renew.timer --no-pager",
  },
  "firewall-status": {
    text: "firewall-cmd --state && firewall-cmd --list-all",
    note: "“not running” means that it blocks nothing. “command not found” means that firewalld is not installed. The rules with the priority 15432 are those of Redgres.",
  },
  "firewall-numbered": {
    title: "List the rules for single addresses",
    text: "firewall-cmd --list-rich-rules",
  },
  "firewall-allow-ssh": {
    text: "firewall-offline-cmd --add-service=ssh",
    note: "For a firewall that is off. Do this before you turn it on, or you lock yourself out. If SSH uses another port than 22, write --add-port=PORT/tcp with the number of that port.",
  },
  "firewall-enable": {
    text: "systemctl enable --now firewalld.service",
  },
  "firewall-allow-from": {
    text: "RULE='rule family=\"ipv4\" source address=\"ADDRESS\" port port=\"PORT\" protocol=\"tcp\" accept'\nfirewall-cmd --add-rich-rule=\"$RULE\"\nfirewall-cmd --permanent --add-rich-rule=\"$RULE\"",
    note: "ADDRESS is the IP address that may connect, PORT the number of the port. For an IPv6 address write ipv6 in place of ipv4. The second line works at once, the third also after a restart.",
  },
  "firewall-delete": {
    text: "RULE='LINE'\nfirewall-cmd --remove-rich-rule=\"$RULE\"\nfirewall-cmd --permanent --remove-rich-rule=\"$RULE\"",
    note: "LINE is the whole line of the rule, as the list shows it. Do not delete the rule for SSH.",
  },
  "health-updates-look": {
    text: "dnf makecache --refresh",
  },
  "health-updates-list": {
    text: "dnf list --upgrades",
  },
  "health-updates-install": {
    text: "dnf upgrade",
  },
  "health-updates-security": {
    text: "dnf upgrade --security",
    note: "It lists the packages and asks first. Services that use an updated library can restart, PostgreSQL too. PostgreSQL itself comes from another place and is not among them.",
  },
  "ssh-passwords-close": {
    text: "printf '%s\\n' 'PasswordAuthentication no' 'KbdInteractiveAuthentication no' >/etc/ssh/sshd_config.d/00-keys-only.conf\nsshd -t && systemctl try-reload-or-restart sshd",
  },
  "ssh-passwords-open": {
    text: "rm /etc/ssh/sshd_config.d/00-keys-only.conf\nsystemctl try-reload-or-restart sshd",
  },
  "health-packages-clean": {
    text: "dnf clean packages",
  },
  "health-packages-repair": {
    text: "dnf history redo last",
    note: "Does the last installation again, for one that ended in the middle. If PostgreSQL, PgBouncer or Docker is among the packages, it restarts. It lists the packages and asks first.",
  },
  "health-packages-unused": {
    text: "dnf autoremove",
    note: "Old kernels are not among them: the system keeps the newest three by itself. It lists the packages and asks first. Answer N if the list names PostgreSQL, PgBouncer or Docker.",
  },
  "health-crashes": {
    text: "coredumpctl list --no-pager",
    note: "One line for each. “No coredumps found” is good.",
  },
  "health-crashes-delete": {
    text: "rm -f /var/lib/systemd/coredump/core.*",
  },
  "health-restart-needed": {
    text: "dnf needs-restarting -r",
    note: "The last line says it, and the lines above name the packages that wait for it.",
  },
  "files-env-edit": {
    text: "vi /etc/redgres/redgres.env",
    note: "Opens the editor vi. Press i to write. To save, press Esc, type :wq and press Enter. To leave without saving, type :q! instead. Restart the console afterwards.",
  },
};
