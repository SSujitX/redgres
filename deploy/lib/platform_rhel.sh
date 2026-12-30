#!/usr/bin/env bash
# What only AlmaLinux 9 and 10 need (ADR-021): dnf and rpm, the repositories, a
# PostgreSQL that is laid out like the one of Debian, and the labels of SELinux.
# Only platform.sh calls this. Needs common.sh and mutate.sh.
# The libraries share variables, which this check cannot see in one file.
# shellcheck disable=SC2034,SC2154
set -euo pipefail

# --- dnf and rpm ---

# dnf waits by itself while another run holds its lock. Packages that are only
# recommended stay out, as on Debian. The umask of the installer would close the
# folders of dnf to everyone else.
redgres_dnf_run() {
  (umask 022 && exec "${REDGRES_DNF:-/usr/bin/dnf}" -y --setopt=install_weak_deps=False \
    --setopt=clean_requirements_on_remove=False "$@" </dev/null)
}

redgres_dnf() {
  local log rc=0
  if ! redgres_live; then
    redgres_run_quiet dnf redgres_dnf_run "$@"
    return $?
  fi
  log="$(/usr/bin/mktemp "${REDGRES_RUN_DIR:-/tmp}/redgres-cmd.XXXXXX")" || return 1
  # shellcheck disable=SC2064
  trap "rm -f $(printf '%q' "${log}")" RETURN
  REDGRES_COMMAND_OUTPUT="${log}"
  if redgres_dnf_run "$@" 2>&1 | redgres_dnf_progress 500 >"${log}"; then rc=0; else rc="${PIPESTATUS[0]}"; fi
  if [[ "${rc}" -eq 0 ]]; then redgres_file_to_log "${log}"; else redgres_show_failure dnf "${log}"; fi
  /usr/bin/rm -f "${log}"
  return "${rc}"
}

redgres_rpm_version() {
  local version
  version="$(/usr/bin/rpm -q --qf '%|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}' "$1" 2>/dev/null)" || return 1
  printf '%s' "${version}"
}

redgres_dnf_candidate() {
  local found
  [[ "$1" =~ ^[A-Za-z0-9][A-Za-z0-9+._-]*$ ]] || return 1
  found="$(redgres_dnf_run -q repoquery --latest-limit=1 --arch=x86_64,noarch --qf '%{evr}' "$1" 2>/dev/null)" || return 1
  [[ "${found%%$'\n'*}" =~ ^[0-9][A-Za-z0-9.+:~^_-]*$ ]] || return 1
  printf '%s\n' "${found%%$'\n'*}"
}

redgres_dnf_install() {
  local pkg="$1"
  [[ "${pkg}" =~ ^[A-Za-z0-9][A-Za-z0-9+._-]*$ ]] || redgres_die "invalid package name ${pkg}"
  if redgres_package_installed "${pkg}"; then
    redgres_log "package already-correct ${pkg}=$(redgres_rpm_version "${pkg}")"
    return 0
  fi
  redgres_dnf install "${pkg}" || return 1
  # Unlike dpkg, rpm calls a package installed before its files are on the disk.
  /usr/bin/sync -f /usr 2>/dev/null || true
  redgres_package_installed "${pkg}" || return 1
  redgres_log "installed ${pkg}=$(redgres_rpm_version "${pkg}")"
}

# rpm calls a package installed before its own script ran, and after a power cut its files can
# be empty. So everything that an interrupted run brought is installed once more.
redgres_dnf_finish_interrupted() {
  local dir names file
  local -a again
  dir="$(redgres_state_dir)"
  [[ -f "${dir}/coming" && ! -L "${dir}/coming" ]] || return 0
  # rpm gives the files of a package their names when all of them are there. Before that one is
  # called postgres;6b34ab16, and nobody looks for it again. Another dnf can work by now.
  /usr/bin/find /usr /etc -xdev -regextype posix-extended -regex '.*;[0-9a-f]{8}' ! -type d \
    -newerct "@$(/usr/bin/stat -c %Y "${dir}/before")" ! -newerct "@$((EPOCHSECONDS - SECONDS))" -delete 2>/dev/null || true
  names="$(redgres_record_names)" || return 1
  mapfile -t again < <(LC_ALL=C /usr/bin/comm -13 "${dir}/coming" - <<<"${names}" | /usr/bin/grep -v '^gpg-pubkey-')
  [[ "${#again[@]}" -gt 0 ]] || return 0
  # The script of container-selinux writes in this list of the policy. Without it a repair of labels
  # takes those of the files in containers as well.
  file="${REDGRES_SELINUX_TYPES:-/etc/selinux/targeted/contexts/customizable_types}"
  ! redgres_file_is_lost "${file}" || { /usr/bin/rm -f "${file}" && again+=(selinux-policy-targeted); }
  redgres_log "installed once more after the interruption: ${again[*]}"
  # rpm keeps settings that are not as it brought them, because the owner could have changed them.
  while IFS= read -r file; do
    ! redgres_file_is_lost "${file}" || /usr/bin/rm -f -- "${file}"
  done < <(/usr/bin/rpm -qc "${again[@]}" 2>/dev/null)
  redgres_dnf reinstall "${again[@]}" || {
    # A version that the servers no longer have must not stop the installation for good.
    redgres_package_refresh || return 1
    redgres_log "NOT installed once more. If something of them does not work: dnf reinstall ${again[*]}"
  }
  /usr/bin/sync -f /usr 2>/dev/null || true
}

# firewalld does not start with an empty zone, as a power cut leaves one, and Docker does not
# start without firewalld. Only for what was not here before.
redgres_firewalld_finish_interrupted() {
  local file lost=0
  for file in /etc/firewalld/{zones,policies}/*.xml; do
    redgres_file_is_lost "${file}" && ! /usr/bin/grep -qsxF "path ${file}" "$(redgres_state_dir)/before" || continue
    redgres_log "firewalld: removed ${file}, which the interruption left empty"
    /usr/bin/rm -f -- "${file}" && lost=1
  done
  [[ "${lost}" -eq 1 && "$(/usr/bin/systemctl is-active firewalld.service 2>/dev/null)" != inactive ]] || return 0
  /usr/bin/systemctl reset-failed firewalld.service docker.service 2>/dev/null || true
  redgres_run_quiet 'firewalld restart' /usr/bin/systemctl restart firewalld.service || redgres_die 'firewalld did not start'
}

# In the version of the server that is installed. Without it dnf takes the newest, and
# a new server with it, which then restarts. ARGS: MAJOR
redgres_rhel_add_contrib() {
  local name="postgresql$1-contrib" version rc=0
  ! redgres_package_installed "${name}" || return 0
  version="$(redgres_rpm_version "postgresql$1-server")" || return 0
  redgres_record_start "${name}"
  redgres_dnf_install "${name}-${version}" || rc=$?
  redgres_record_end "${name}"
  [[ "${rc}" -eq 0 ]] ||
    redgres_log "extensions of PostgreSQL: NOT installed, so a database that uses pg_trgm or another of them cannot come back from a backup. To install them: dnf install ${name}-${version}"
  return "${rc}"
}

# Asks for the program, not for the package: curl can be there as curl-minimal, which
# would have to go for the package of that name.
redgres_rhel_base_packages() {
  local program package
  while read -r program package; do
    [[ -x "${program}" ]] || redgres_package_install "${package}" || return 1
  done <<'EOF'
/usr/bin/curl curl
/usr/bin/cmp diffutils
/usr/bin/gpg gnupg2
/usr/bin/hostname hostname
/usr/bin/openssl openssl
/usr/bin/ps procps-ng
/usr/bin/setpriv util-linux
/usr/bin/tar tar
/usr/sbin/logrotate logrotate
/usr/sbin/runuser util-linux
EOF
  if redgres_selinux_on; then
    redgres_package_install policycoreutils-python-utils || return 1
  fi
}

# --- repositories ---

# ARGS: FILE. Stdin becomes a file of /etc/yum.repos.d.
redgres_rhel_write_repository() {
  redgres_write_file "${REDGRES_YUM_DIR:-/etc/yum.repos.d}/$1" 644 root
}

# Where the signing keys are kept.
redgres_rhel_key() {
  printf '%s/%s' "${REDGRES_RPM_KEY_DIR:-/etc/pki/rpm-gpg}" "$1"
}

# The PostgreSQL project publishes the key and its fingerprint at
# https://yum.postgresql.org/keys/. AlmaLinux and EPEL have packages with the same
# names as some of these, so this repository goes first.
redgres_rhel_enable_pgdg() {
  local key
  key="$(redgres_rhel_key redgres-pgdg.asc)"
  redgres_install_signing_key https://download.postgresql.org/pub/repos/yum/keys/PGDG-RPM-GPG-KEY-RHEL \
    D4BF08AE67A0B4C7A1DBCCD240BCA2B408B40D20 "${key}" || return 1
  redgres_rhel_write_repository redgres-postgresql.repo <<EOF || return 1
[redgres-postgresql-${postgres_version}]
name=PostgreSQL ${postgres_version} of the PostgreSQL project
baseurl=https://download.postgresql.org/pub/repos/yum/${postgres_version}/redhat/rhel-\$releasever-\$basearch
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=file://${key}
priority=1

[redgres-postgresql-common]
name=Common packages of the PostgreSQL project
baseurl=https://download.postgresql.org/pub/repos/yum/common/redhat/rhel-\$releasever-\$basearch
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=file://${key}
priority=1
EOF
  # AlmaLinux 9 has PostgreSQL as a module too, and an enabled one hides these packages.
  if [[ "${REDGRES_OS_VERSION_ID%%.*}" == 9 ]]; then
    redgres_dnf -q module disable postgresql || return 1
  fi
  redgres_log "enabled the repository of the PostgreSQL project for ${REDGRES_OS_CODENAME}"
}

# https://docs.docker.com/engine/install/centos/
redgres_rhel_enable_docker() {
  local key
  key="$(redgres_rhel_key redgres-docker.asc)"
  redgres_install_signing_key https://download.docker.com/linux/centos/gpg 060A61C51B558A7F742B77AAC52FEB6B621E9F35 "${key}" || return 1
  redgres_rhel_write_repository docker-ce.repo <<EOF || return 1
[docker-ce-stable]
name=Docker CE Stable
baseurl=https://download.docker.com/linux/centos/\$releasever/\$basearch/stable
enabled=1
gpgcheck=1
gpgkey=file://${key}
EOF
  redgres_log "enabled Docker's own repository for ${REDGRES_OS_CODENAME}"
}

# Zones and policies without what is only true at the moment. ARGS: [--permanent]
redgres_firewalld_rules() {
  { firewall-cmd "$@" --list-all-zones && firewall-cmd "$@" --list-all-policies; } 2>/dev/null |
    /usr/bin/sed -E 's/^([^ ].*) \(.*\)$/\1/; /^  interfaces:/d'
}

# Docker writes its rules with iptables, and through firewalld when that runs. AlmaLinux 10
# leaves iptables out, and its kernel modules are in a package of their own. Docker only
# recommends both.
redgres_rhel_enable_iptables() {
  local kernel kernels now saved
  redgres_package_install iptables-nft || return 1
  # The kernel that runs, and the one after the next restart. One that is not from
  # AlmaLinux has no such package.
  kernels="$(uname -r) $(rpm -q --qf '%{INSTALLTIME} %{VERSION}-%{RELEASE}.%{ARCH}\n' kernel-modules-core 2>/dev/null |
    /usr/bin/sort -n | /usr/bin/sed -n '$s/.* //p' || true)"
  for kernel in ${kernels}; do
    redgres_package_installed "kernel-modules-core-${kernel}" || continue
    ! modinfo -k "${kernel}" xt_addrtype >/dev/null 2>&1 || continue
    redgres_package_install "kernel-modules-extra-${kernel}" ||
      redgres_die "Docker needs the package kernel-modules-extra for the kernel ${kernel}, and it could not be installed. Update the server (dnf upgrade), restart it, then run this command again"
  done
  # firewalld looks for iptables only when it reads its settings, and forgets then what is not saved.
  if firewall-cmd --state >/dev/null 2>&1 && ! firewall-cmd --direct --passthrough ipv4 -S >/dev/null 2>&1; then
    now="$(redgres_firewalld_rules)" && saved="$(redgres_firewalld_rules --permanent)" && [[ "${now}" == "${saved}" ]] ||
      redgres_die "firewalld must read its settings again before Docker can run, and has rules that are not saved. Keep them with 'firewall-cmd --runtime-to-permanent' or drop them with 'firewall-cmd --reload', then run this command again"
    firewall-cmd --reload >/dev/null || return 1
    redgres_log 'firewalld read its settings again, so that it finds iptables'
  fi
}

# ARGS: KEY FILE
redgres_rhel_enable_cloudflared() {
  redgres_rhel_write_repository cloudflared.repo <<EOF
[cloudflared-stable]
name=cloudflared-stable
baseurl=https://pkg.cloudflare.com/cloudflared/rpm
enabled=1
gpgcheck=1
gpgkey=file://$1
EOF
}

# --- PostgreSQL ---

# Every cluster on this host as "VERSION NAME PORT STATUS", like pg_lsclusters. Those of
# PGDG are called main here, the one of AlmaLinux itself (/var/lib/pgsql/data) is data.
redgres_rhel_lsclusters() {
  local root="${REDGRES_PG_ROOT:-}" path version name unit status
  for path in "${root}"/var/lib/pgsql/*/data/PG_VERSION "${root}/var/lib/pgsql/data/PG_VERSION"; do
    [[ -e "${path}" ]] || continue
    path="${path%/PG_VERSION}"
    if [[ "${path}" == "${root}/var/lib/pgsql/data" ]]; then
      version="$(redgres_read_file "${path}/PG_VERSION" | /usr/bin/tr -cd '0-9.')" name=data unit=postgresql.service
    else
      path="${path%/data}"
      version="${path##*/}" name=main unit="postgresql-${path##*/}.service"
    fi
    status=down
    ! /usr/bin/systemctl is-active --quiet "${unit}" 2>/dev/null || status=online
    printf '%s %s 5432 %s\n' "${version:-unknown}" "${name}" "${status}"
  done
  # A unit or a drop-in can put the data anywhere. Such a cluster is named by its folder.
  while IFS= read -r path; do
    printf '%s %s 5432 unknown\n' "${path%/*}" "${path##*/}"
  done < <(/usr/bin/grep -RhsE -D skip '^[^#;]*PGDATA=' "${root}/etc/systemd/system" "${root}/run/systemd/system" \
    "${root}/usr/local/lib/systemd/system" "${root}/usr/lib/systemd/system" |
    /usr/bin/sed -nE "s#.*PGDATA=[\"']?(/[^\"' ]*[^\"' /]).*#\1#p" |
    /usr/bin/grep -Ev '^/var/lib/pgsql/([0-9.]+/)?data$' | LC_ALL=C /usr/bin/sort -u)
}

# Where Debian has its settings. Everything that differs between two clusters is there,
# and the file in the data folder, which belongs to initdb, only points to it.
redgres_rhel_cluster_settings() {
  local version="$1"
  cat <<EOF
# Settings of PostgreSQL ${version}. The files in conf.d are read after this one.
unix_socket_directories = '/run/postgresql'
# The server writes one log, and logrotate keeps it short.
log_destination = 'stderr'
logging_collector = on
log_directory = '/var/log/postgresql'
log_filename = 'postgresql-${version}-main.log'
log_file_mode = 0640
log_rotation_age = 0
log_rotation_size = 0
log_line_prefix = '%m [%p] %q%u@%d '
EOF
}

redgres_rhel_cluster_pointer() {
  local dir="/etc/postgresql/$1/main"
  cat <<EOF

# Redgres: the settings of this server are in ${dir}, and what is there counts.
include '${dir}/postgresql.conf'
hba_file = '${dir}/pg_hba.conf'
ident_file = '${dir}/pg_ident.conf'
include_dir '${dir}/conf.d'
EOF
}

# Debian has this rule in postgresql-common. The folder is not of root alone, so the
# account has to be named.
redgres_rhel_postgres_logrotate() {
  cat <<'EOF'
/var/log/postgresql/*.log {
  weekly
  rotate 10
  nodateext
  copytruncate
  delaycompress
  compress
  notifempty
  missingok
  su root root
}
EOF
}

redgres_as_postgres() {
  redgres_run_as postgres "$@" </dev/null
}

# Gives a cluster the layout of Debian. Runs again after an interruption: the pointer in
# the data folder comes last and says that all of it was done. ARGS: MAJOR
redgres_rhel_lay_out_cluster() {
  local version="$1" root="${REDGRES_PG_ROOT:-}" data dir name text
  data="$(redgres_postgres_datadir "${version}")"
  dir="${root}/etc/postgresql/${version}/main"
  /usr/bin/install -d -m 0755 "${root}/etc/postgresql" "${root}/etc/postgresql/${version}" || return 1
  /usr/bin/install -d -m 0755 -o postgres -g postgres "${dir}" || return 1
  redgres_as_postgres /usr/bin/mkdir -p -m 0755 "${dir}/conf.d" || return 1
  /usr/bin/install -d -m 1775 -o root -g postgres "${root}/var/log/postgresql" || return 1
  redgres_rhel_postgres_logrotate | redgres_write_file "${root}/etc/logrotate.d/redgres-postgresql" 644 root || return 1
  if ! redgres_file_has_line "${data}/postgresql.conf" "include '${dir#"${root}"}/postgresql.conf'"; then
    redgres_rhel_cluster_settings "${version}" | redgres_write_file "${dir}/postgresql.conf" 644 postgres || return 1
    for name in pg_hba.conf pg_ident.conf; do
      text="$(redgres_read_file "${data}/${name}")" && [[ -n "${text}" ]] || return 1
      printf '%s\n' "${text}" | redgres_write_file "${dir}/${name}" 640 postgres || return 1
    done
    text="$(redgres_read_file "${data}/postgresql.conf")" && [[ -n "${text}" ]] || return 1
    { printf '%s\n' "${text}" && redgres_rhel_cluster_pointer "${version}"; } |
      redgres_write_file "${data}/postgresql.conf" 600 postgres || return 1
  fi
  redgres_rhel_restore_labels "${root}/etc/postgresql" "${root}/var/log/postgresql" "${root}/etc/logrotate.d/redgres-postgresql"
}

redgres_rhel_startcluster() {
  redgres_rhel_lay_out_cluster "$1" || return 1
  redgres_run_quiet 'PostgreSQL enable' /usr/bin/systemctl enable "postgresql-$1.service" || return 1
  redgres_run_quiet 'PostgreSQL start' /usr/bin/systemctl start "postgresql-$1.service"
}

# The package made the data folder, empty. ARGS: MAJOR
redgres_rhel_createcluster() {
  redgres_run_quiet 'PostgreSQL cluster' redgres_as_postgres "/usr/pgsql-$1/bin/initdb" \
    -D "$(redgres_postgres_datadir "$1")" --encoding=UTF8 --locale=C.UTF-8 --auth-local=peer --auth-host=scram-sha-256 || return 1
  redgres_rhel_startcluster "$1"
}

# The same as ssl-cert makes on Debian: ten years, readable for its group. The key comes
# last, because its presence says that both are there. ARGS: CERTIFICATE KEY
redgres_rhel_make_snakeoil() {
  local cert="$1" key="$2" name
  /usr/bin/getent group ssl-cert >/dev/null || /usr/sbin/groupadd --system ssl-cert || return 1
  name="$(/usr/bin/hostname)"
  # A name in a certificate has 64 characters at most.
  [[ "${name}" =~ ^[A-Za-z0-9.-]{1,64}$ ]] || name=localhost
  /usr/bin/openssl req -x509 -newkey rsa:2048 -sha256 -nodes -days 3650 -subj "/CN=${name}" \
    -addext "subjectAltName=DNS:${name}" -keyout "${key}.new" -out "${cert}.new" >/dev/null 2>&1 || return 1
  /usr/bin/chmod 644 "${cert}.new" && /usr/bin/chgrp ssl-cert "${key}.new" && /usr/bin/chmod 640 "${key}.new" &&
    /usr/bin/mv -fT "${cert}.new" "${cert}" && /usr/bin/mv -fT "${key}.new" "${key}"
}

# --- SELinux ---

redgres_selinux_on() {
  [[ -x /usr/sbin/selinuxenabled ]] && /usr/sbin/selinuxenabled
}

# Files that are renamed into place keep the label of the folder they were made in.
redgres_rhel_restore_labels() {
  ! redgres_selinux_on || /usr/sbin/restorecon -RF "$@" >/dev/null 2>&1 || true
}
