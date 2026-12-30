#!/usr/bin/env bash
# The copies away from the server (ADR-030) against a real storage with S3 and a real server
# with SFTP: sent by the helper, fetched by the command of a new server, over a line that
# breaks, with a clock that is wrong and with a key that may not delete.
# Needs Docker, Go and openssl. About a minute, and 200 MB of memory.
#   scripts/copies-check.sh [regular expression for the tests]
set -euo pipefail
export MSYS_NO_PATHCONV=1

s3_image=versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158
# OpenSSH comes from the packages of this system, and the check says which one it was.
system_image="${REDGRES_COPIES_IMAGE:-debian:13@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c}"
# All that scripts/skipped-tests.txt says this check runs.
only="${1:-^Test(AReal|CopiesToAReal|FetchFromReal)}"

cd "$(dirname "$0")/.."
name="${REDGRES_COPIES_NAME:-redgres-copies-check}"
work="$(mktemp -d)"
# What Docker and Go take for a path on Windows.
shared="${work}"
! command -v cygpath >/dev/null || shared="$(cygpath -m "${work}")"

clean() {
  docker rm -f -v "${name}-s3" "${name}-sftp" >/dev/null 2>&1 || true
  docker network rm "${name}" >/dev/null 2>&1 || true
  docker image rm "${name}" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap clean EXIT
trap 'exit 130' INT TERM

secret() { openssl rand -hex 20; }

echo '== programs'
for one in internal/copystore internal/copies cmd/redgres; do
  CGO_ENABLED=0 GOOS=linux go test -c -o "${shared}/$(basename "${one}").test" "./${one}"
done

echo '== servers'
# The storage has a certificate of a maker that only this check trusts.
(
  cd "${work}"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=redgres-check -keyout ca.key -out ca.pem \
    -addext basicConstraints=critical,CA:TRUE 2>/dev/null
  openssl req -newkey rsa:2048 -nodes -subj /CN=storage.test -keyout storage.key -out storage.csr 2>/dev/null
  printf 'subjectAltName=DNS:storage.test,DNS:line.test\n' >storage.ext
  openssl x509 -req -in storage.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 2 -extfile storage.ext -out storage.pem 2>/dev/null
  chmod 644 storage.key
)
docker build -q -t "${name}" - >/dev/null <<EOF
FROM ${system_image}
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends openssh-server curl ca-certificates >/dev/null \
  && mkdir -p /run/sshd && useradd -m backup-user && install -d -o root /home/backup-user/readonly
EOF
docker network create "${name}" >/dev/null

root_id=check root_secret="$(secret)" writer_id=writer writer_secret="$(secret)" sftp_password="$(secret)"
docker run -d --name "${name}-s3" --network "${name}" --network-alias storage.test -v "${shared}:/work:ro" --tmpfs /data:size=400m --tmpfs /accounts \
  -e ROOT_ACCESS_KEY_ID="${root_id}" -e ROOT_SECRET_ACCESS_KEY="${root_secret}" "${s3_image}" \
  --port :7070 --region eu-central-1 --cert /work/storage.pem --key /work/storage.key --iam-dir /accounts posix /data >/dev/null
mkdir "${work}/keys"
# OpenSSH hangs up for some minutes after so many wrong tries as the tests make.
docker run -d --name "${name}-sftp" --network "${name}" --network-alias server.test -v "${shared}/keys:/keys" -e PASSWORD="${sftp_password}" "${name}" \
  sh -c 'echo "backup-user:${PASSWORD}" | chpasswd && forgive=""; if /usr/sbin/sshd -T -o PerSourcePenalties=no >/dev/null 2>&1; then forgive="-o PerSourcePenalties=no"; fi
    exec /usr/sbin/sshd -D -e ${forgive} -o StrictModes=no -o AuthorizedKeysFile=/keys/backup-user -o Subsystem="sftp internal-sftp"' >/dev/null

# here COMMAND...: in a container of its own beside the servers. line.test leads to itself.
here() {
  docker run --rm -i --network "${name}" --add-host line.test:127.0.0.1 -v "${shared}:/work" --tmpfs /tmp:size=600m -e SSL_CERT_FILE=/work/ca.pem \
    -e REDGRES_TEST_S3_ADDRESS=storage.test:7070 -e REDGRES_TEST_S3_REGION=eu-central-1 \
    -e REDGRES_TEST_S3_KEY_ID="${root_id}" -e REDGRES_TEST_S3_SECRET="${root_secret}" \
    -e REDGRES_TEST_S3_WRITER_ID="${writer_id}" -e REDGRES_TEST_S3_WRITER_SECRET="${writer_secret}" \
    -e REDGRES_TEST_SFTP_ADDRESS=server.test:22 -e REDGRES_TEST_SFTP_USER=backup-user -e REDGRES_TEST_SFTP_PASSWORD="${sftp_password}" \
    -e REDGRES_TEST_SFTP_KEYS=/work/keys/backup-user "${name}" "$@"
}

for try in 1 2 3 4 5 6 7 8 9 10; do
  docker exec "${name}-s3" versitygw admin --allow-insecure --region eu-central-1 --access "${root_id}" --secret "${root_secret}" \
    --endpoint-url https://127.0.0.1:7070 create-user --access "${writer_id}" --secret "${writer_secret}" --role user >"${work}/user.log" 2>&1 && break
  [[ "${try}" != 10 ]] || { cat "${work}/user.log"; docker logs --tail 20 "${name}-s3"; exit 1; }
  sleep 1
done
here bash -s <<'EOF'
set -euo pipefail
ask() { curl -sS --fail-with-body --cacert /work/ca.pem --aws-sigv4 aws:amz:eu-central-1:s3 --user "${REDGRES_TEST_S3_KEY_ID}:${REDGRES_TEST_S3_SECRET}" "$@"; }
for bucket in client-check helper-check; do
  ask -X PUT "https://storage.test:7070/${bucket}" --data-binary '<CreateBucketConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><LocationConstraint>eu-central-1</LocationConstraint></CreateBucketConfiguration>'
  # Everything but deleting.
  ask -X PUT "https://storage.test:7070/${bucket}?policy=" --data-binary '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["writer"]},
    "Action":["s3:PutObject","s3:GetObject","s3:ListBucket","s3:ListBucketMultipartUploads","s3:AbortMultipartUpload","s3:ListMultipartUploadParts"],
    "Resource":["arn:aws:s3:::'"${bucket}"'","arn:aws:s3:::'"${bucket}"'/*"]}]}'
done
/usr/sbin/sshd -V 2>&1 | sed -n 1p
EOF
docker exec "${name}-s3" versitygw --version | sed -n 1p

failed=0
for one in copystore copies redgres; do
  echo "== ${one}"
  here bash -c "cd /tmp && /work/${one}.test -test.v -test.timeout 10m -test.run '${only}'" >"${work}/${one}.log" 2>&1 || failed=1
  grep -E '^ *--- |_test.go:[0-9]+|^panic|^ok|^PASS|^FAIL' "${work}/${one}.log" | cut -c1-400 || tail -n 20 "${work}/${one}.log"
  # A check that skips proves nothing.
  if grep -q -- '--- SKIP' "${work}/${one}.log"; then failed=1; fi
done

echo '== what is left of copies that were cut off'
left="$(docker exec "${name}-s3" sh -c 'find /data/*/.sgwtmp -type f 2>/dev/null' || true)"
[[ -z "${left}" ]] || { echo "${left}"; failed=1; }
if [[ "${failed}" != 0 ]]; then
  for one in s3 sftp; do echo "== the end of ${one}"; docker logs --tail 40 "${name}-${one}" 2>&1 || true; done
  exit 1
fi
echo 'All of it worked.'
