#!/usr/bin/env bash
# The root job that looks after the certificate for db and rs (deploy/systemd/issue-tls.sh),
# with real certificates. certbot, PostgreSQL and PgBouncer are small scripts here: a
# service shows a new certificate after its reload, as the real one does.
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
base="${HOME:-${repo}}"
[[ "${EUID}" -ne 0 ]] || base=/var/lib
work="$(mktemp -d "${base}/redgres-certificate-test.XXXXXX")"
chmod 755 "${work}"
trap 'rm -rf -- "${work}"' EXIT
failures=0

openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "${work}/key.pem" 2>/dev/null
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "${work}/other.pem" 2>/dev/null
mkdir "${work}/ca"
cat >"${work}/ca.cnf" <<EOF
[ca]
default_ca = own
[own]
new_certs_dir = ${work}/ca
database = ${work}/ca/index
rand_serial = yes
default_md = sha256
policy = any
copy_extensions = copy
unique_subject = no
[any]
commonName = supplied
[req]
distinguished_name = any_name
[any_name]
EOF

# ARGS: FILE FIRST_DAY LAST_DAY NAME.... Days count from today.
cert() {
  local file="$1" from="$2" until="$3" names
  shift 3
  names="$(printf ',DNS:%s' "$@")"
  : >"${work}/ca/index"
  openssl req -new -key "${work}/key.pem" -subj "/CN=$1" -config "${work}/ca.cnf" \
    -addext "subjectAltName=${names#,}" -out "${work}/csr" 2>/dev/null
  openssl ca -batch -selfsign -notext -config "${work}/ca.cnf" -keyfile "${work}/key.pem" -in "${work}/csr" \
    -startdate "$(date -u -d "${from} days" +%Y%m%d%H%M%SZ)" -enddate "$(date -u -d "${until} days" +%Y%m%d%H%M%SZ)" \
    -out "${file}" 2>/dev/null
}
cert "${work}/fresh.pem" -5 85 db.example.com rs.example.com
cert "${work}/newer.pem" -1 89 db.example.com rs.example.com
cert "${work}/ending.pem" -70 20 db.example.com rs.example.com
cert "${work}/mine.pem" -300 10 db.example.net

# The job as it is, only with these programs, these folders, and without other accounts.
job="${repo}/deploy/systemd/issue-tls.sh"
for part in 'PATH=/usr/sbin:/usr/bin:/sbin:/bin' '/usr/bin/getent passwd' 'su -s /bin/sh "${user}" -c' 'owner="${4:-root}"' '/etc/pgbouncer'; do
  grep -Fq -- "${part}" "${job}" || { printf 'not ok - the job has no %s any more\n' "${part}"; exit 1; }
done

# Runs BODY on a server whose certificate is in use in PostgreSQL and PgBouncer.
t() {
  local name="$1" body="$2" out rc=0
  mkdir -p "${work}/case"
  out="$(REPO="${repo}" C="${work}" W="${work}/case" bash -c '
    set -euo pipefail
    mkdir -p "${W}"/{bin,state,live/db.example.com,certs,pgbouncer,served} "${W}/pg/18/main/conf.d"
    sed -e "s#^PATH=.*#PATH=${W}/bin:/usr/sbin:/usr/bin:/sbin:/bin#" -e "s#/usr/bin/getent passwd#true#" \
      -e "s#su -s /bin/sh \"\${user}\" -c#/bin/sh -c#" -e "s#owner=\"\${4:-root}\"#owner=root#" \
      -e "s#/etc/pgbouncer#${W}/pgbouncer#g" "${REPO}/deploy/systemd/issue-tls.sh" >"${W}/job"
    export W C REDGRES_TLS_ISSUE_REQUEST_FILE="${W}/request" REDGRES_TLS_ISSUE_RESULT_FILE="${W}/state/issue.result"
    export REDGRES_CERTBOT_DNS_TOKEN_FILE="${W}/dns.ini" REDGRES_CERT_LIVE_DIR="${W}/live" REDGRES_TLS_CERT_DIR="${W}/certs"
    export REDGRES_TLS_TARGETS_FILE="${W}/targets" REDGRES_TLS_LINEAGE_FILE="${W}/lineage" REDGRES_PGBOUNCER_INI="${W}/pgbouncer.ini"
    export REDGRES_POSTGRES_CONFIG_ROOT="${W}/pg" REDGRES_TLS_SERVED_DIR="${W}/served" REDGRES_CERTBOT_BIN="${W}/bin/certbot"
    echo "dns_cloudflare_api_token = canary" >"${W}/dns.ini"
    echo "${W}/live/db.example.com" >"${W}/lineage"
    printf "%s\n" postgres_cluster=18/main pgbouncer=1 pgbouncer_user=postgres >"${W}/targets"
    printf "%s\n" "client_tls_cert_file = x" "client_tls_key_file = y" >"${W}/pgbouncer.ini"
    echo "ssl = on" >"${W}/pg/18/main/conf.d/redgres-ssl.conf"
    cat >"${W}/bin/pg_ctlcluster" <<"EOF"
#!/bin/sh
echo "pg_ctlcluster $*" >>"${W}/calls"
[ -e "${W}/deaf-postgres" ] || cp "${W}/pg/18/main/redgres-fullchain.pem" "${W}/served/5432.pem"
EOF
    cat >"${W}/bin/systemctl" <<"EOF"
#!/bin/sh
echo "systemctl $*" >>"${W}/calls"
[ "$*" != "reload pgbouncer" ] || [ -e "${W}/deaf-pgbouncer" ] || cp "${W}/pgbouncer/redgres-fullchain.pem" "${W}/served/6432.pem"
EOF
    cat >"${W}/bin/certbot" <<"EOF"
#!/bin/sh
echo "certbot $*" >>"${W}/calls"
[ ! -e "${W}/state/renewal.running" ] || echo "the console sees it" >>"${W}/calls"
[ ! -e "${W}/hang" ] || sleep 20
[ ! -e "${W}/certbot-says" ] || { cat "${W}/certbot-says" >&2; exit 1; }
case "$*" in *--dry-run*) [ ! -e "${W}/trial-says" ] || { cat "${W}/trial-says" >&2; exit 1; }; exit 0 ;; esac
[ ! -e "${W}/certbot-brings" ] || cp "$(cat "${W}/certbot-brings")" "${W}/live/db.example.com/fullchain.pem"
EOF
    chmod +x "${W}"/bin/*
    # ARGS: CERTIFICATE. What Let'"'"'s Encrypt gave last.
    lives() { cp "${C}/$1.pem" "${W}/live/db.example.com/fullchain.pem"; cp "${C}/key.pem" "${W}/live/db.example.com/privkey.pem"; }
    look() { : >"${W}/calls"; rc=0; bash "${W}/job" >"${W}/out" 2>&1 || rc=$?; }
    ask() { printf "%s\n" "$@" >"${W}/request"; look; }
    has() { grep -qx -- "$1" "${W}/state/renewal.result" || { cat "${W}/state/renewal.result" "${W}/out"; return 1; }; }
    hasnt() { [[ -f "${W}/state/renewal.result" ]] && ! grep -q -- "^$1" "${W}/state/renewal.result"; }
    called() { grep -q -- "$1" "${W}/calls" || { cat "${W}/calls" "${W}/out"; return 1; }; }
    quiet() { ! grep -Eq "certbot|reload" "${W}/calls" || { cat "${W}/calls"; return 1; }; }
    # ARGS: PORT CERTIFICATE
    shows() { cmp "${W}/served/$1.pem" "${C}/$2.pem"; }
    until_of() { date -u -d "$(openssl x509 -in "${C}/$1.pem" -noout -enddate | cut -d= -f2)" +%Y-%m-%dT%H:%M:%SZ; }
    trap "echo \"failed: \${BASH_COMMAND}\"" ERR
    lives fresh; look; [[ "${rc}" -eq 0 ]]; shows 5432 fresh 2>/dev/null || cp "${C}/fresh.pem" "${W}/served/5432.pem"
    cp "${C}/fresh.pem" "${W}/served/6432.pem"
    '"${body}" 2>&1)" || rc=$?
  if [[ "${rc}" -eq 0 ]]; then
    printf 'ok - %s\n' "${name}"
  else
    printf 'not ok - %s (rc=%s)\n%s\n' "${name}" "${rc}" "$(printf '%s\n' "${out}" | tail -n 12 | sed 's/^/   /')"
    failures=$((failures + 1))
  fi
  rm -rf -- "${work}/case"
}

t 'a certificate in use and with time left: one look, nothing else' '
  look; quiet; has "until=$(until_of fresh)"; hasnt copy_failed; hasnt renewal; hasnt answer
  grep -Eqx "looked_at=[0-9T:-]+Z" "${W}/state/renewal.result"
  [[ "$(stat -c %a "${W}/state/renewal.result")" == 644 && ! -s "${W}/out" ]]'
t 'without a certificate of Redgres there is nothing to look after' '
  rm "${W}/lineage"; look; [[ "${rc}" -eq 0 && ! -e "${W}/state/renewal.result" ]]; quiet
  echo "/elsewhere/db.example.com" >"${W}/lineage"; look; [[ "${rc}" -eq 0 && ! -e "${W}/state/renewal.result" ]]; quiet'
t 'what certbot renewed goes to both services' '
  lives newer; look; [[ "${rc}" -eq 0 ]]; shows 5432 newer; shows 6432 newer; cmp "${W}/certs/fullchain.pem" "${C}/newer.pem"
  grep -Fqx "client_tls_cert_file = ${W}/pgbouncer/redgres-fullchain.pem" "${W}/pgbouncer.ini"
  grep -Fqx "ssl_cert_file = '"'"'${W}/pg/18/main/redgres-fullchain.pem'"'"'" "${W}/pg/18/main/conf.d/redgres-ssl.conf"
  has "until=$(until_of newer)"; hasnt copy_failed; look; quiet'
t 'a copy that failed is taken back, said, and tried again until it works' '
  : >"${W}/deaf-postgres"; lives newer; look
  has copy_failed=postgres; cmp "${W}/certs/fullchain.pem" "${C}/fresh.pem"; shows 5432 fresh
  # PgBouncer has what PostgreSQL has, so both are as they were.
  shows 6432 fresh; [[ -z "$(ls -A "${W}/state" | grep tls-copy || true)" ]]
  look; has copy_failed=postgres; called "pg_ctlcluster 18 main reload"
  rm "${W}/deaf-postgres"; look; hasnt copy_failed; shows 5432 newer; shows 6432 newer'
t 'a service that still shows the old one gets the new one again' '
  lives newer; look; cp "${C}/fresh.pem" "${W}/served/6432.pem"
  look; called "systemctl reload pgbouncer"; shows 6432 newer; look; quiet'
t 'PgBouncer is stopped: PostgreSQL gets the certificate all the same' '
  rm "${W}/served/6432.pem"; : >"${W}/deaf-pgbouncer"; lives newer; look
  hasnt copy_failed; shows 5432 newer; cmp "${W}/pgbouncer/redgres-fullchain.pem" "${C}/newer.pem"'
t 'a certificate of the owner for another name is left alone' '
  cp "${C}/mine.pem" "${W}/served/5432.pem"; look; quiet; shows 5432 mine'
t 'a key that does not fit goes nowhere' '
  lives newer; cp "${C}/other.pem" "${W}/live/db.example.com/privkey.pem"; look
  has copy_failed=files; shows 5432 fresh; cmp "${W}/certs/fullchain.pem" "${C}/fresh.pem"'
t 'stopped in the middle of a copy: both services keep what they had' '
  printf "#!/bin/sh\n[ ! -e \"\${W}/hang\" ] || case \"\$*\" in *-fingerprint*) sleep 20 ;; esac\nexec /usr/bin/openssl \"\$@\"\n" >"${W}/bin/slow"
  chmod +x "${W}/bin/slow"; export REDGRES_OPENSSL_BIN="${W}/bin/slow"; : >"${W}/hang"; lives newer; : >"${W}/calls"
  setsid bash "${W}/job" >"${W}/out" 2>&1 & run=$!
  for _ in $(seq 100); do ! grep -q "reload pgbouncer" "${W}/calls" || break; sleep 0.1; done
  called "reload pgbouncer"; rm "${W}/hang"; kill -TERM -- "-${run}"; wait "${run}" || true
  cmp "${W}/certs/fullchain.pem" "${C}/fresh.pem"; shows 6432 fresh; [[ -z "$(ls -A "${W}/state" | grep tls-copy || true)" ]]
  look; hasnt copy_failed; shows 6432 newer; shows 5432 newer'

t 'a certificate that certbot did not renew in time is renewed here' '
  lives ending; look; called "certbot renew --cert-name db.example.com .*--force-renewal"
  called "the console sees it"; [[ ! -e "${W}/state/renewal.running" ]]
  # It said it did, and nothing new came: the date says so.
  has "until=$(until_of ending)"; hasnt renewal_failed
  sed -i "s/^renewal_at=.*/renewal_at=2020-01-01T00:00:00Z/" "${W}/state/renewal.result"
  echo "${C}/newer.pem" >"${W}/certbot-brings"; look; has "until=$(until_of newer)"; shows 5432 newer; shows 6432 newer; hasnt renewal_failed'
t 'a renewal that failed is said, and tried again after 20 hours, not every hour' '
  lives ending; echo "Error determining zone_id: 9109 Invalid access token." >"${W}/certbot-says"; look
  has renewal_failed=credentials; called "certbot renew"; shows 5432 ending
  look; has renewal_failed=credentials; quiet
  sed -i "s/^renewal_at=.*/renewal_at=$(date -u -d "21 hours ago" +%Y-%m-%dT%H:%M:%SZ)/" "${W}/state/renewal.result"
  rm "${W}/certbot-says"; echo "${C}/newer.pem" >"${W}/certbot-brings"; look; hasnt renewal_failed; shows 5432 newer
  ! grep -rq canary "${W}/state" "${W}/out"'
t 'what the last look said is over when certbot renewed after all' '
  lives ending; echo "DNS problem: NXDOMAIN" >"${W}/certbot-says"; look; has renewal_failed=dns
  lives newer; look; hasnt renewal_failed; has "until=$(until_of newer)"'
t 'the time that Lets Encrypt named is kept, also when the owner asks' '
  lives ending; when="$(date -u -d "3 hours" "+%Y-%m-%d %H:%M:%S")"
  echo "too many certificates (5) already issued for this exact set of identifiers, retry after ${when} UTC: see" >"${W}/certbot-says"
  look; has renewal_failed=rate_limited; has "renewal_retry_after=${when/ /T}Z"; called "certbot renew"
  id="$(printf "a%.0s" {1..32})"; ask renew "${id}" db.example.com rs.example.com
  has "answer=${id}"; has renewal_failed=rate_limited; ! grep -q certbot "${W}/calls"'

id=0123456789abcdef0123456789abcdef
t 'get it again: renewed when it is time, and brought to both services in any case' '
  id='"${id}"'; ask renew "${id}" db.example.com rs.example.com; [[ "${rc}" -eq 0 && ! -e "${W}/request" && ! -e "${W}/state/active.request" ]]
  has "answer=${id}"; called "certbot renew --cert-name db.example.com"; ! grep -q force-renewal "${W}/calls" || exit 1; called "pg_ctlcluster 18 main reload"; called "systemctl reload pgbouncer"
  look; hasnt answer'
t 'get it again that fails says why, and what is in use stays issued' '
  id='"${id}"'; lives ending; look; echo issued >"${W}/state/issue.result"
  echo "Error determining zone_id: 6003 Invalid request headers" >"${W}/certbot-says"
  ask renew "${id}" db.example.com rs.example.com
  has "answer=${id}"; has renewal_failed=credentials; hasnt copy_failed; [[ "$(cat "${W}/state/issue.result")" == issued ]]
  rm "${W}/dns.ini"; ask renew "${id}" db.example.com rs.example.com; [[ "${rc}" -eq 1 ]]
  has "answer=${id}"; has renewal_failed=credentials; [[ "$(cat "${W}/state/issue.result")" == issued && ! -e "${W}/state/active.request" ]]'
t 'a new token is tried at once, with a trial that changes nothing' '
  id='"${id}"'; ask new_token "${id}"; [[ "${rc}" -eq 0 && ! -e "${W}/state/active.request" ]]
  has "answer=${id}"; called "certbot renew --cert-name db.example.com .*--dry-run"; grep -Eq "^trial_at=" "${W}/state/renewal.result"; hasnt trial_failed
  ! grep -q reload "${W}/calls" || exit 1
  echo "Unable to determine zone_id for db.example.com using zone names" >"${W}/certbot-says"; ask new_token "${id}"; has trial_failed=credentials'
t 'Cloudflare that does not answer is not taken for a token that is wrong' '
  id='"${id}"'; for says in "dependency 0 network request connection error: Connection refused" "dependency 10013 Internal server error" \
    "credentials 1000 Invalid API Token" "credentials 10000 Authentication error"; do
    echo "Unable to determine zone_id for db.example.com using zone names: [example.com]. The error from Cloudflare was: ${says#* }." >"${W}/certbot-says"
    ask new_token "${id}"; has "trial_failed=${says%% *}"
  done'
t 'a new token ends the wait of a renewal that the old one spoiled' '
  id='"${id}"'; lives ending; echo "Invalid access token" >"${W}/certbot-says"; look; has renewal_failed=credentials
  rm "${W}/certbot-says"; echo "${C}/newer.pem" >"${W}/certbot-brings"; ask new_token "${id}"
  has "answer=${id}"; hasnt renewal_failed; shows 5432 newer; shows 6432 newer'
t 'a new token before the first certificate: an answer, and no order' '
  id='"${id}"'; rm "${W}/lineage"; ask new_token "${id}"; has "answer=${id}"; hasnt trial; quiet'
t 'a request that is not one is refused' '
  for ask in "renew;../../x;db.example.com;rs.example.com" "new_token;0123" "renew;'"${id}"'" "renew;'"${id}"';db.example.com;-x" "new_token;'"${id}"';db.example.com"; do
    IFS=";" read -ra lines <<<"${ask}"; ask "${lines[@]}"; [[ "${rc}" -eq 1 && ! -e "${W}/state/active.request" ]]; quiet
  done'
t 'get it again repeats a trial that failed, because with time left nothing is renewed' '
  id='"${id}"'; again() { ask renew "${id}" db.example.com rs.example.com; }
  echo "DNS problem: NXDOMAIN" >"${W}/trial-says"; ask new_token "${id}"; has trial_failed=dns
  sed -i "s/^trial_at=.*/trial_at=2020-01-01T00:00:00Z/" "${W}/state/renewal.result"
  again; called "certbot renew .*--dry-run"; has trial_failed=dns; ! grep -q "^trial_at=2020" "${W}/state/renewal.result" || exit 1
  rm "${W}/trial-says"; again; called "certbot renew .*--dry-run"; hasnt trial_failed; again; ! grep -q dry-run "${W}/calls" || exit 1
  # As long as the test server wants to wait, nobody asks it.
  when="$(date -u -d "3 hours" "+%Y-%m-%d %H:%M:%S")"
  echo "too many failed authorizations (5) for \"db.example.com\" in the last 1h0m0s, retry after ${when} UTC: see" >"${W}/trial-says"
  ask new_token "${id}"; has trial_failed=rate_limited; again; ! grep -q dry-run "${W}/calls" || exit 1; has "trial_retry_after=${when/ /T}Z"
  # A certificate that came says more than the trial before it.
  lives ending; echo "${C}/newer.pem" >"${W}/certbot-brings"; again; hasnt trial; shows 5432 newer'
t 'a token whose request never came is taken over by the next look' '
  id='"${id}"'; mine="${W}/var/secrets/certbot-dns.ini"; copy="${W}/state/certbot-dns.ini"; mkdir -p "${W}/var/secrets"
  sed -i -e "s#/var/lib/redgres/secrets/certbot-dns.ini#${mine}#" -e "s#\"/var/lib/redgres\"#\"${W}/var\"#" "${W}/job"
  export REDGRES_CERTBOT_DNS_TOKEN_FILE="${mine}"; token() { echo "dns_cloudflare_api_token = $1" >"${mine}"; }
  # Without a copy of root, which is so after a disconnect, there is nothing to replace.
  token canary-1; look; quiet; [[ ! -e "${copy}" ]]
  ask new_token "${id}"; grep -q canary-1 "${copy}"; look; quiet
  token canary-2; look; called "certbot renew .*--dry-run"; grep -q canary-2 "${copy}"; grep -q "^trial_at=" "${W}/state/renewal.result"; hasnt answer; look; quiet
  echo "canary-3 is no such line" >"${mine}"; look; [[ "${rc}" -eq 0 ]]; quiet; grep -q canary-2 "${copy}"; ! grep -q canary "${W}/out" || exit 1
  ask new_token "${id}"; [[ "${rc}" -eq 1 ]]; quiet; has "answer=${id}"; has trial_failed=credentials; grep -q canary-2 "${copy}"
  rm "${mine}"; look; [[ "${rc}" -eq 0 && ! -s "${W}/out" ]]; quiet'

# The path unit starts the job again for as long as a request is there.
t 'what stands in the place of a request and is none is removed, never followed' '
  echo mine >"${W}/far"; export REDGRES_TLS_PAUSE_SECONDS=30
  for odd in mkdir mkfifo "ln -s ${W}/far" "ln -s ${W}/request"; do
    ${odd} "${W}/request"; look; [[ "${rc}" -eq 0 && ! -e "${W}/request" && ! -L "${W}/request" ]] || { echo "still there: ${odd}"; exit 1; }
    quiet; has "until=$(until_of fresh)"; grep -q "was no request" "${W}/out"
  done
  mkdir "${W}/request"; echo x >"${W}/request/full"; look; [[ ! -e "${W}/request" && -f "$(echo "${W}"/request.not-a-file.*)/full" && "$(cat "${W}/far")" == mine ]]'
t 'a request that nobody can remove: the job waits before it can start again' '
  export REDGRES_TLS_PAUSE_SECONDS=2; mkdir -p "${W}/state/active.request/x"; from="${SECONDS}"; look
  has "until=$(until_of fresh)"; grep -q "waits before it can start again" "${W}/out"; [[ $((SECONDS - from)) -ge 2 ]]'
t 'certbot that cannot even begin is a failure, and no request stays' '
  id='"${id}"'; mkdir -p "${W}/state/certbot.output/x"
  ask new_token "${id}"; has "answer=${id}"; has trial_failed=dependency; quiet
  lives ending; look; has renewal_failed=dependency; ! grep -q certbot "${W}/calls" || exit 1
  ask db.example.org rs.example.org; [[ "${rc}" -eq 1 && ! -e "${W}/state/active.request" ]]; ! grep -q certbot "${W}/calls" || exit 1
  grep -qx reason=dependency "${W}/state/issue.result"'
t 'an end that nobody foresaw answers the request all the same' '
  printf "%s\n" db.example.org rs.example.org >"${W}/request"; : >"${W}/calls"; rc=0
  bash "${W}/job" >&- 2>"${W}/out" || rc=$?; called "certbot certonly"
  [[ "${rc}" -ne 0 && ! -e "${W}/state/active.request" ]]; grep -qx reason=dependency "${W}/state/issue.result"'
t 'a stop leaves the request, and the next run goes on with it' '
  id='"${id}"'; : >"${W}/hang"; printf "%s\n" new_token "${id}" >"${W}/request"; : >"${W}/calls"
  setsid bash "${W}/job" >"${W}/out" 2>&1 & run=$!
  for _ in $(seq 100); do ! grep -q "certbot renew" "${W}/calls" || break; sleep 0.1; done
  called "certbot renew"; kill -TERM -- "-${run}"; wait "${run}" || true
  [[ -e "${W}/state/active.request" && ! -e "${W}/state/renewal.running" ]]; hasnt answer
  rm "${W}/hang"; look; has "answer=${id}"; hasnt trial_failed; [[ ! -e "${W}/state/active.request" ]]'
t 'names that the certificate does not have are issued, not renewed' '
  ask renew '"${id}"' db.example.org rs.example.org; called "certbot certonly .*-d db.example.org -d rs.example.org"; ! grep -q "certbot renew" "${W}/calls"'
t 'after a disconnect nothing is said any more' '
  look; ask cleanup_domain_tls; [[ "${rc}" -eq 0 && ! -e "${W}/state/renewal.result" && "$(cat "${W}/state/cleanup.result")" == cleaned ]]'
t 'a list of services that the installer did not write: nothing is touched' '
  lives newer; echo pgbouncer=maybe >"${W}/targets"; look; [[ "${rc}" -eq 1 ]]; quiet; shows 5432 fresh; grep -q "was left alone" "${W}/out"'
t 'only PostgreSQL is in the hands of Redgres' '
  printf "%s\n" postgres_cluster=18/main pgbouncer=0 >"${W}/targets"; cp "${W}/pgbouncer.ini" "${W}/ini"; cp "${C}/fresh.pem" "${W}/served/6432.pem"
  lives newer; look; shows 5432 newer; shows 6432 fresh; cmp "${W}/ini" "${W}/pgbouncer.ini"; hasnt copy_failed; look; quiet'

t 'the hook of certbot starts the job for the certificate of Redgres, and for no other' '
  sed "s#^PATH=.*#PATH=${W}/bin:/usr/bin:/bin#" "${REPO}/deploy/systemd/redgres-copy-certs.sh" >"${W}/hook"
  : >"${W}/calls"; RENEWED_LINEAGE="${W}/live/other.example.com" bash "${W}/hook"; bash "${W}/hook"; [[ ! -s "${W}/calls" ]]
  RENEWED_LINEAGE="${W}/live/db.example.com" bash "${W}/hook"; [[ "$(cat "${W}/calls")" == "systemctl start --no-block redgres-tls-issue.service" ]]
  rm "${W}/lineage"; : >"${W}/calls"; RENEWED_LINEAGE="${W}/live/db.example.com" bash "${W}/hook"; [[ ! -s "${W}/calls" ]]'

printf 'certificate_job_failures=%s\n' "${failures}"
[[ "${failures}" -eq 0 ]]
