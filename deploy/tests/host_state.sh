#!/usr/bin/env bash
# Is a server after the uninstall what it was before the installation?
#
#   host_state.sh save FOLDER          writes down the state of this server, as root
#   host_state.sh compare FOLDER FOLDER
#                                      the state before and after: prints what differs with
#                                      its reason, and ends with 1 when something has none
#
# HOST_STATE_SKIP holds more folders to leave out, separated by spaces.
# It changes nothing outside of FOLDER, and needs no package: a minimal Debian has all of it.
set -uo pipefail
export LC_ALL=C PATH=/usr/sbin:/usr/bin:/sbin:/bin

# Folders whose content is not looked at: what lives in memory, and what apt and dnf
# downloaded.
SKIP='/proc /sys /dev /run /tmp /var/cache/apt /var/lib/apt/lists /var/cache/dnf /var/cache/libdnf5'

# --- save ---

have() { command -v "$1" >/dev/null 2>&1; }

# PATH <tab> kind, mode, owner <tab> what is in it: a checksum, or where a link leads.
save_files() {
  local skip=() folder accounts
  for folder in ${SKIP} ${HOST_STATE_SKIP:-} "${out}"; do
    skip+=(-path "${folder}" -prune -o)
  done
  # The third field is the day of the last change of a password, so an account that is made after
  # midnight would be another one. The rest of the line counts.
  accounts="$(cut -d: -f1,2,4- /etc/shadow | sha256sum | cut -c1-64)"
  find / "${skip[@]}" -type f -print0 2>/dev/null | xargs -0 -r sha256sum -- 2>/dev/null |
    awk -v accounts="${accounts}" '{ sum = substr($0, 1, 64); sub(/^\\?[0-9a-f]+ [ *]/, ""); if ($0 == "/etc/shadow") sum = accounts; print $0 "\t" sum }' | sort >"${out}/sums"
  find / "${skip[@]}" -printf '%p\t%y %m %u:%g\t%l\n' 2>/dev/null | sort >"${out}/found"
  awk -F '\t' 'NR == FNR { sum[$1] = $2; next } { print $1 "\t" $2 "\t" ($1 in sum ? sum[$1] : $3) }' \
    "${out}/sums" "${out}/found" >"${out}/files"
  rm -f "${out}/sums" "${out}/found"
}

# PATH <tab> PACKAGE, with the names that the folders of today have.
save_owners() {
  if have dpkg-query; then
    awk '{ name = FILENAME; sub(/.*\//, "", name); sub(/\.list$/, "", name); print $0 "\t" name }' /var/lib/dpkg/info/*.list
  else
    rpm -qa --qf '[%{FILENAMES}\t%{=NAME}\n]'
  fi | sed -E 's#^/(bin|sbin|lib|lib32|lib64|libx32)(/|\t)#/usr/\1\2#' | sort -u
}

# NAME <tab> version and state.
save_packages() {
  if have dpkg-query; then
    dpkg-query -W -f '${binary:Package}\t${Version} ${db:Status-Status}\n'
  else
    # Every key has the name gpg-pubkey. Its summary says whose it is.
    rpm -qa --qf '%{NAME}\t%{VERSION}-%{RELEASE}\t%{SUMMARY}\n' | awk -F '\t' '$1 == "gpg-pubkey" { print $1 "-" $2 "\tkey of " $3; next } { print $1 "\t" $2 }'
  fi | sort | awk -F '\t' '$1 == name { line = line ", " $2; next } { if (name) print name "\t" line; name = $1; line = $2 } END { print name "\t" line }'
}

save_marks() {
  if have apt-mark; then apt-mark showmanual; else dnf -C -q repoquery --userinstalled --qf '%{name}' 2>/dev/null; fi | sort -u
}

save_firewall() {
  local tool
  if have ufw; then ufw status verbose; ufw show added; fi
  if have firewall-cmd; then
    for tool in '' --permanent; do
      firewall-cmd ${tool} --list-all-zones
      firewall-cmd ${tool} --list-all-policies
      firewall-cmd ${tool} --direct --get-all-rules
    done
  fi 2>/dev/null
  for tool in iptables ip6tables; do
    have "${tool}-save" || continue
    "${tool}-save" 2>/dev/null | sed -E '/^#/d; /^COMMIT/d; s/ \[[0-9]+:[0-9]+\]$//' | awk -v tool="${tool}" '
      /^\*/ { table = $0; next }
      # A table without rules is as good as none.
      /^:[^ ]+ ACCEPT$/ { next }
      { print tool, table, $0 }'
  done
  if have nft; then
    nft list ruleset 2>/dev/null | sed -E 's/counter packets [0-9]+ bytes [0-9]+ ?//' |
      awk '/^table/ { table = $2 " " $3; next } /^\t(chain|set|map)/ { chain = $2; next } /^\t\ttype .* policy accept;/ { next }
        /^\t\t/ { gsub(/\t+/, " "); print "nft", table, chain $0 }'
  fi
  return 0
}

save_units() {
  # Without the session of whoever asks.
  systemctl list-unit-files --no-legend --plain 2>/dev/null | awk '$2 != "transient" { print $1, $2 }'
  # What runs. A job that comes and goes by itself says nothing.
  systemctl list-units --no-legend --plain --type=service,socket,timer,path,swap 2>/dev/null |
    awk '$3 == "active" || $3 == "failed" { print $1, $3 }' |
    grep -Ev '^(user@|user-runtime-dir@|session-|run-|systemd-(hostnamed|timedated|localed)\.|packagekit|polkit|dnf-makecache\.service|apt-daily)'
}

save_docker() {
  have docker && docker info >/dev/null 2>&1 || return 0
  docker ps -a --format 'container {{.Names}}'
  docker images -a --format 'image {{.Repository}} {{.ID}}'
  docker volume ls --format 'volume {{.Name}}'
  docker network ls --format 'network {{.Name}}'
}

save_settings() {
  local own=.
  # A container has only these for itself. It shares the rest with every other one.
  ! systemd-detect-virt -c -q 2>/dev/null || own='^(net\.|kernel\.(shm|msg|sem|domainname)|fs\.mqueue\.)'
  # What counts or changes by itself says nothing.
  sysctl -a 2>/dev/null | grep -E "${own}" | grep -Ev '^(fs\.(dentry-state|file-nr|inode-|quota|aio-nr|binfmt)|kernel\.(random|ns_last_pid|pty\.nr|hostname|spl|perf_event_max|sched_domain)|net\.netfilter\.nf_conntrack_count|dev\.|sunrpc\.|user\.)'
}

save_kernel() {
  hostname
  echo "release $(uname -r)"
  ! have semodule || semodule -lfull 2>/dev/null | awk '{ print "selinux module", $1, $2 }'
  awk 'NR > 1 { print "swap", $1 }' /proc/swaps
  ip -o link 2>/dev/null | awk -F ': ' '{ sub(/@.*/, "", $2); print "network", $2 }'
  findmnt -rn -o TARGET,FSTYPE 2>/dev/null | grep -Ev '^/(proc|sys|dev|run)(/| )' | sed 's/^/mount /'
  find /var/log/journal /run/log/journal -mindepth 1 -maxdepth 1 -name '*.*' -printf 'journal %f\n' 2>/dev/null
}

# A UDP port from the range for outgoing questions belongs to somebody who asks for a name or the
# time at this moment, and is gone a second later. TCP lists only who really listens.
save_ports() {
  local first last
  read -r first last </proc/sys/net/ipv4/ip_local_port_range
  ss -Hlntu 2>/dev/null | awk -v first="${first:-32768}" -v last="${last:-60999}" '
    { port = $5; sub(/.*:/, "", port) }
    $1 != "udp" || port + 0 < first + 0 || port + 0 > last + 0 { print $1, $5 }'
}

save() {
  [[ "${EUID}" -eq 0 ]] || { echo 'host_state.sh: run it as root' >&2; exit 2; }
  mkdir -p "$1" && chmod 700 "$1" && out="$(cd "$1" && pwd -P)" || exit 2
  # First, because the rest writes to logs.
  save_files
  save_owners >"${out}/owners"
  save_packages >"${out}/packages"
  save_marks >"${out}/marks"
  getent passwd | sort >"${out}/accounts"
  getent group | sort >"${out}/groups"
  save_units | sort -u >"${out}/units"
  save_firewall | sort -u >"${out}/firewall"
  save_docker | sort -u >"${out}/docker"
  save_settings | sort -u >"${out}/settings"
  save_kernel | sort -u >"${out}/kernel"
  save_ports | sort -u >"${out}/ports"
  printf 'the state of %s is in %s: %s files, %s packages\n' "$(hostname)" "$1" \
    "$(wc -l <"${out}/files")" "$(wc -l <"${out}/packages")"
}

# --- compare ---

# Differences that are not of Redgres: an extended regular expression for the whole line
# "SUBJECT NAME", a tab, the reason. The first that fits counts.
reasons() {
  cat <<'EOF'
files /var/log/(journal(/[^/]*)?(/(system|user-[0-9]+)(@[^/]*)?\.journal~?)?|dpkg\.log|alternatives\.log|apt(/.*)?|dnf.*|hawkey\.log|syslog|messages|auth\.log|secure|kern\.log|cron(\.log)?|daemon\.log|user\.log|maillog|mail\.log|debug|wtmp(\.db)?|btmp|lastlog|ufw\.log|firewalld|audit(/.*)?|cloud-init.*|unattended-upgrades(/.*)?|sssd(/.*)?|tuned(/.*)?|chrony(/.*)?|sysstat(/.*)?|sa(/.*)?|dmesg|README|[^/]*(\.[0-9]+(\.gz)?|-[0-9]{8}))	logs of the system
files /var/lib/(dpkg|rpm|dnf|apt|swcatalog|PackageKit|update-notifier|ubuntu-release-upgrader|unattended-upgrades|command-not-found|ucf|needrestart)(/.*)?	lists of the package manager
files /usr/lib/sysimage(/.*)?	lists of the package manager
files /var/backups/(apt|dpkg|alternatives)\..*	copies that a daily job of the system makes of its lists
files /var/cache/(debconf|man|ldconfig|fontconfig|app-info|swcatalog|PackageKit|snapd|cracklib|apparmor|fwupd|fwupdmgr|private/fwupdmgr|motd-news)(/.*)?	caches that the system makes again
files /usr/lib/python3[^/]*/(.*/)?__pycache__(/.*)?	caches that the system makes again
files /usr/share/info/dir(\.old)?	caches that the system makes again
files /usr/lib/fontconfig(/cache(/.*)?)?	caches that the system makes again
files /etc/xml(/catalog\.rpmsave)?	list of other packages, which rpm keeps because they had written into it
files /etc/ld\.so\.cache	caches that the system makes again
files (/etc/(passwd|shadow|group|gshadow|subuid|subgid)-|/var/lib/sgml-base/supercatalog\.old)	copy that the system keeps of the list before its last change
files /etc/firewalld/zones/[^/]+\.xml\.old	copy that firewalld keeps of a zone before its last change; the zone itself is compared
files /etc/selinux/[a-z]+/policy/policy\.[0-9]+	policy that SELinux builds again from its modules, which are compared by name
files /etc/selinux/[a-z]+/contexts/files/file_contexts\.[A-Za-z0-9]{10}	half a list of SELinux, which its tool leaves when it is killed
files /etc/\.(pwd\.lock|updated)	lock of the list of accounts
files /var/\.updated	lock of the list of accounts
files /var/lib/(systemd/(timers(/stamp-(apt|dpkg|man|fstrim|e2scrub|motd|update|logrotate|dnf|unbound|raid|plocate|systemd|fwupd|snapd|sysstat|ua|esm|mdadm|xfs|apport)[^/]*)?|random-seed|credential\.secret|catalog/database|coredump|linger|rfkill|timesync(/clock)?|network(/.*)?)|logrotate(/.*)?|private/systemd(/.*)?|plocate(/.*)?|chrony(/.*)?|NetworkManager(/.*)?|cloud(/.*)?|dhcp(/.*)?|dhclient(/.*)?|selinux(/.*)?|rsyslog(/.*)?|authselect(/.*)?|fwupd(/.*)?|snapd(/.*)?|sss(/.*)?|landscape(/.*)?|ubuntu-advantage(/.*)?|amazon(/.*)?|misc(/.*)?|initramfs-tools(/.*)?|shim-signed(/.*)?|grub(/.*)?|os-prober(/.*)?|xfsprogs(/.*)?)	what the system notes for itself
files /var/spool/anacron/cron\.(daily|weekly|monthly)	what the system notes for itself
files /(usr/share/man/man[0-9]|etc/apparmor\.d/disable)	empty folder of the image, which the package manager removes
files /usr/share/(locale/[^/]+(/LC_MESSAGES)?|man/[^/]+(/man[0-9][^/]*)?)	empty folders for languages, which rpm leaves
empty /(etc|usr)/.*	empty folders, which rpm leaves when a package did not say that they are its own
files /var/tmp/systemd-private-[^/]*(/.*)?	folder of a running service, with a new name at every start
files /var/tmp/rpm-tmp\.[^/]*	script of a package, which rpm leaves when it is killed
files /var/lib/rpm-state/file_contexts\.pre(\.[^/]*)?	note of a script of a package, which rpm leaves when it is killed
files /(root|home/[^/]*)/\.(bash_history|lesshst|viminfo|cache(/.*)?|local(/.*)?|ssh(/.*)?|wget-hsts|gnupg(/.*)?)	what whoever works on the server leaves
files /etc/fwupd/fwupd\.conf	fwupd closes its own file at its first start
files /etc/systemd/system/timers\.target\.wants/apt-listchanges\.timer	a job of the system that turns itself off once it is done
units apt-listchanges\.timer .*	a job of the system that turns itself off once it is done
files /(boot(/.*)?|vmlinuz.*|initrd.*|usr/lib/(modules|firmware/[0-9][^/]*)(/.*)?)	a newer kernel of the system
packages (linux-.*|kernel(-(core|modules|modules-core|tools|tools-libs|headers|devel))?)	a newer kernel of the system
(packages|marks) (tar|gpg-pubkey-[^ ]+ \(with tar\))	the one command brings tar where it is missing, and it stays, with the key of its packages (docs/INSTALLER_SPEC.md)
kernel release .*	a newer kernel of the system
units (motd-news|apt-news|esm-cache|ua-|fwupd|man-db|logrotate|fstrim|e2scrub|update-notifier|systemd-tmpfiles-clean|dpkg-db-backup|snapd).*	jobs of the system that come and go
units (ldconfig|ufw|udisks2|sssd-kcm|systemd-(fsck-root|fsckd|hwdb-update|journal-catalog-update|machine-id-commit|sysusers|update-done))\.service active	jobs of the system that a start needs or not
settings net\.((bridge|netfilter)\..*|nf_conntrack_max .*)	a kernel module that stays loaded until the server restarts
settings net\.ipv4\.(tcp_fastopen_key|tcp_mem|udp_mem) .*	a value that the kernel chooses at every start
settings (fs\.(file-max|(epoll|inotify)\.max_user_watches)|kernel\.threads-max|user\.max_[a-z]+_namespaces|vm\.user_reserve_kbytes) .*	a value that the kernel chooses at every start
settings net\.ipv4\.conf\.(en|eth)[^.]*\.accept_redirects .*	UFW decides it for a network card, but only at a start
EOF
}

# ARGS: SUBJECT. Lines "SUBJECT<tab>NAME<tab>what happened", for lists of plain lines.
compare_lines() {
  comm -13 "${before}/$1" "${after}/$1" | sed "s/^/$1\t/; s/\$/\tis new/"
  comm -23 "${before}/$1" "${after}/$1" | sed "s/^/$1\t/; s/\$/\tis gone/"
}

compare_packages() {
  awk -F '\t' '
    NR == FNR { was[$1] = $2; next }
    { now[$1] = 1 }
    !($1 in was) { fresh[$1] = $2; next }
    # A newer version is an update of the system.
    was[$1] != $2 && $2 !~ / installed/ && was[$1] ~ / installed/ { print "packages\t" $1 "\t" was[$1] " became " $2 }
    END {
      for (name in was) if (!(name in now)) print "packages\t" name "\tis gone"
      # Only a tar that came before the installer explains a key that stays, and only that of AlmaLinux.
      for (name in fresh) print "packages\t" name ("tar" in fresh && fresh[name] ~ /^key of .*AlmaLinux/ ? " (with tar)" : "") "\tis new"
    }' "${before}/packages" "${after}/packages"
}

# Files of a package that is new are a part of it, and it is in the list itself.
new_packages() {
  awk -F '\t' 'NR == FNR { was[$1] = 1; next } !($1 in was) { sub(/:.*/, "", $1); print $1 }' "${before}/packages" "${after}/packages"
}

# Files of a package that the system updated, or of a kernel it brought, are no trace.
updated_packages() {
  awk -F '\t' '
    NR == FNR { was[$1] = $2; next }
    ($1 in was && was[$1] != $2) || (!($1 in was) && $1 ~ /^(linux-|kernel)/) { sub(/:.*/, "", $1); print $1 }' "${before}/packages" "${after}/packages"
}

compare_files() {
  { updated_packages && new_packages; } >"${work}/updated"
  cat "${before}/owners" "${after}/owners" | sort -u | awk -F '\t' '
    NR == FNR { updated[$1] = 1; next }
    { name = $2; sub(/:.*/, "", name) }
    name in updated { print $1 }' "${work}/updated" - >"${work}/updated-files"
  # dpkg takes an empty folder away with the package. rpm does so only when the package says
  # that the folder is its own, and those of PostgreSQL and its extensions often do not.
  awk -F '\t' -v updated="${work}/updated-files" -v rpm="$(have dpkg-query || echo 1)" '
    BEGIN { while ((getline line < updated) > 0) skip[line] = 1 }
    # Python, for example, writes into a folder that came with a package.
    function in_new_folder(path) {
      while (sub(/\/[^\/]*$/, "", path) && path != "") if (path in skip && !(path in meta)) return 1
      return 0
    }
    NR == FNR { meta[$1] = $2; body[$1] = $3; next }
    {
      now[$1] = 1
      if ($1 in skip) next
      if (!($1 in meta)) {
        if (in_new_folder($1)) next
        fresh[$1] = 1
        if ($2 !~ /^d/) for (path = $1; sub(/\/[^\/]*$/, "", path) && path != "";) holds[path] = 1
        else folder[$1] = 1
        next
      }
      what = ""
      if (meta[$1] != $2) what = "was " meta[$1] ", is " $2
      if (body[$1] != $3) what = (what ? what ", and " : "") "has other content"
      if (what) print "files\t" $1 "\t" what
    }
    END {
      for (path in fresh) print (rpm && path in folder && !(path in holds) ? "empty" : "files") "\t" path "\tis new"
      for (path in meta) if (!(path in now) && !(path in skip)) print "files\t" path "\tis gone"
    }' "${before}/files" "${after}/files"
}

# Of a folder that is new or gone as a whole, only the folder, and one name in it.
shorten() {
  # A slash sorts first, so that a folder is right in front of what is in it.
  tr / '\001' | sort -t $'\t' -k1,1 -k3,3 -k2,2 | tr '\001' / | awk -F '\t' '
    function flush() { if (line != "") print line (below ? " (with " below " in it, such as " inside ")" : "") }
    {
      if ($1 == "files" && what == $3 && index($2, top "/") == 1 && ($3 == "is new" || $3 == "is gone")) { below++; inside = $2; next }
      flush()
      line = $0; top = $2; what = $3; below = 0
      if ($1 != "files") top = "\001"
    }
    END { flush() }'
}

compare() {
  local subject newer=0
  before="$1" after="$2" work="$(mktemp -d)"
  # shellcheck disable=SC2064
  trap "rm -rf '${work}'" EXIT
  {
    compare_files
    compare_packages
    for subject in marks accounts groups units firewall docker settings kernel ports; do
      compare_lines "${subject}"
    done
  } >"${work}/all"
  reasons >"${work}/reasons"
  [[ "$(grep '^release ' "${before}/kernel")" == "$(grep '^release ' "${after}/kernel")" ]] || newer=1
  awk -F '\t' -v left="${work}/left" -v known="${work}/known" -v file="${work}/reasons" -v newer="${newer}" '
    BEGIN {
      while ((getline line < file) > 0) { split(line, part, "\t"); pattern[++n] = "^" part[1] "$"; reason[n] = part[2] }
    }
    {
      # Every kernel has settings of its own. Those that Docker or an installer changes count.
      if (newer && $1 == "settings" && $2 !~ /forward|all\.accept_redirects|overcommit|somaxconn/) { print "a newer kernel of the system" >known; next }
      # A folder with nothing in it is a file like others, and has one more reason.
      for (i = 1; i <= n; i++) if (($1 " " $2) ~ pattern[i] || ($1 == "empty" && ("files " $2) ~ pattern[i])) { print reason[i] >known; next }
      print >left
    }' "${work}/all"
  touch "${work}/left" "${work}/known"
  echo "Differences with a reason: $(wc -l <"${work}/known")"
  sort "${work}/known" | uniq -c | sort -rn | awk '{ n = $1; sub(/^ *[0-9]+ /, ""); printf "  %6d  %s\n", n, $0 }'
  shorten <"${work}/left" >"${work}/short"
  echo "Differences without a reason: $(wc -l <"${work}/short")"
  awk -F '\t' '{ printf "  %-9s %s %s\n", $1, $2, $3 }' "${work}/short"
  [[ ! -s "${work}/short" ]]
}

case "${1:-} $#" in
  'save 2') save "$2" ;;
  'compare 3') compare "$2" "$3" ;;
  *)
    echo 'usage: host_state.sh save FOLDER | compare BEFORE AFTER' >&2
    exit 2
    ;;
esac
