#!/usr/bin/env bash
# A real mail server for TestRealPostfix in internal/notify, as the provider of a mailbox has it: 587 with STARTTLS
# and 465, a sign-in, and no sender but the one of the mailbox. Only for a throwaway machine with Ubuntu or Debian:
# it installs Postfix. REDGRES_REAL_MAIL is the folder it fills, with the certificate and what has arrived.
set -euo pipefail

folder="${1:?FOLDER}"
export DEBIAN_FRONTEND=noninteractive
echo 'postfix postfix/main_mailer_type select Internet Site' | debconf-set-selections
apt-get update -qq
apt-get install -y -qq --no-install-recommends postfix sasl2-bin libsasl2-modules iproute2 openssl >/dev/null

# Not the loopback address: nothing goes there.
own="$(ip -4 route get 192.0.2.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
printf '%s\n' "${own} mail.example.com another.example.com" '127.0.0.1 inside.example.com' >>/etc/hosts

mkdir -p "${folder}" /etc/postfix/tls
cd /etc/postfix/tls
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=test -keyout ca.key -out "${folder}/ca.pem" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj /CN=mail.example.com -keyout server.key -out server.csr 2>/dev/null
openssl x509 -req -in server.csr -CA "${folder}/ca.pem" -CAkey ca.key -CAcreateserial -days 2 \
  -extfile <(echo 'subjectAltName=DNS:mail.example.com') -out server.pem 2>/dev/null

: >"${folder}/box"
chmod 755 "${folder}"
chmod 644 "${folder}/ca.pem"
chmod 666 "${folder}/box" # Postfix writes to a file as nobody
printf '%s\n' "owner: ${folder}/box" >>/etc/aliases
newaliases

echo 'alerts@example.com alerts@example.com' >/etc/postfix/senders
echo 'abcd efgh ijkl mnop' | saslpasswd2 -p -c -u example.com alerts
chown root:postfix /etc/sasldb2
chmod 640 /etc/sasldb2
mkdir -p /etc/postfix/sasl
for way in PLAIN LOGIN; do
  printf '%s\n' 'pwcheck_method: auxprop' 'auxprop_plugin: sasldb' "mech_list: ${way}" 'sasldb_path: /etc/sasldb2' >"/etc/postfix/sasl/${way}.conf"
done

postconf -e myhostname=mail.example.com mydestination=example.com inet_interfaces=all inet_protocols=ipv4 \
  smtpd_tls_cert_file=/etc/postfix/tls/server.pem smtpd_tls_key_file=/etc/postfix/tls/server.key smtpd_tls_auth_only=yes \
  smtpd_sasl_auth_enable=yes smtpd_relay_restrictions=permit_sasl_authenticated,reject_unauth_destination \
  smtpd_sender_login_maps=texthash:/etc/postfix/senders
signed_in='-o smtpd_client_restrictions=permit_sasl_authenticated,reject -o smtpd_sender_restrictions=reject_sender_login_mismatch'
postconf -M 587/inet="587 inet n - n - - smtpd -o smtpd_tls_security_level=encrypt -o smtpd_sasl_path=PLAIN ${signed_in}"
postconf -M 465/inet="465 inet n - n - - smtpd -o smtpd_tls_wrappermode=yes -o smtpd_sasl_path=LOGIN ${signed_in}"
postfix stop 2>/dev/null || true
postfix start
