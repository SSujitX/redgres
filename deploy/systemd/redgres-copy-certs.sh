#!/bin/bash
# certbot runs this after every renewal. When it renewed the certificate of Redgres, the
# job that looks after it brings it to PostgreSQL and PgBouncer and reloads both. The job
# has its own unit, so certbot does not wait, and a copy that fails is repeated by
# redgres-tls-issue.timer: certbot itself would not call this again before the next renewal.
set -euo pipefail
PATH=/usr/sbin:/usr/bin:/sbin:/bin

LINEAGE="${RENEWED_LINEAGE:-}"
LINEAGE_STATE="${REDGRES_TLS_LINEAGE_FILE:-/etc/redgres/tls-lineage}"
[[ -n "${LINEAGE}" && -f "${LINEAGE_STATE}" && ! -L "${LINEAGE_STATE}" ]] || exit 0
[[ "${LINEAGE}" == "$(/usr/bin/head -n1 "${LINEAGE_STATE}")" ]] || exit 0
exec systemctl start --no-block redgres-tls-issue.service
