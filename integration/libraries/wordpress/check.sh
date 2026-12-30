#!/usr/bin/env bash
# A new WordPress with the plug-in Redis Object Cache, set up as the documentation of Redgres says.
set -euo pipefail
cp -a /usr/src/wordpress/. /var/www/html/
wp() { php /usr/local/bin/wp --allow-root --path=/var/www/html "$@"; }
# redis://USER:PASSWORD@HOST:PORT/0
[[ "${REDIS_URL}" =~ ^redis://([^:]+):([^@]+)@([^:]+):([0-9]+)/0$ ]]
wp config create --dbhost="${MARIADB_HOST}" --dbname=wordpress --dbuser=root --dbpass="${MARIADB_PASSWORD}" --skip-check --extra-php <<PHP
define( 'WP_REDIS_HOST', '${BASH_REMATCH[3]}' );
define( 'WP_REDIS_PORT', ${BASH_REMATCH[4]} );
define( 'WP_REDIS_USERNAME', '${BASH_REMATCH[1]}' );
define( 'WP_REDIS_PASSWORD', '${BASH_REMATCH[2]}' );
define( 'WP_REDIS_PREFIX', '${PREFIX}:' );
define( 'WP_REDIS_SELECTIVE_FLUSH', true );
define( 'WP_DEBUG', true );
define( 'WP_DEBUG_DISPLAY', false );
define( 'WP_DEBUG_LOG', '/tmp/debug.log' );
PHP
password="$(head -c 12 /dev/urandom | base64)"
wp core install --url=http://127.0.0.1 --title=Shop --admin_user=owner --admin_password="${password}" --admin_email=owner@example.com --skip-email
wp plugin install /redis-cache.zip --activate
chown -R www-data /var/www/html/wp-content
apache2-foreground >/tmp/apache.log 2>&1 &
page() { curl -fsSL -b /tmp/cookies -c /tmp/cookies "$@"; }
for _ in $(seq 50); do ! page -o /dev/null http://127.0.0.1/wp-login.php 2>/dev/null || break; sleep 0.2; done

# This command wants to empty all of Redis first, and gives up when it may not.
if wp redis enable 2>&1 | grep -v NOPERM; then echo 'wp redis enable works: say so in the documentation'; exit 1; fi
# So the plug-in is turned on where most people do it, on its page.
page -o /dev/null -d log=owner --data-urlencode "pwd=${password}" -d wp-submit=x -d testcookie=1 http://127.0.0.1/wp-login.php
# choose ACTION WANTED: follows the link of a button on that page, and looks for WANTED on the next one.
choose() {
  local link
  page -o /tmp/page 'http://127.0.0.1/wp-admin/options-general.php?page=redis-cache'
  link="$(grep -oE "http[^\"' ]*action=$1&[^\"' ]*" /tmp/page | sort -u | sed -n 1p)"
  [[ -n "${link}" ]] || { echo "no button $1"; return 1; }
  page -o /tmp/page "$(sed 's/&amp;\|&#038;/\&/g' <<<"${link}")"
  grep -q "$2" /tmp/page || { echo "$1 did not work"; return 1; }
  echo "ok $1"
}
choose enable-cache action=disable-cache
status="$(wp redis status)"
grep -E '^(Status|Drop-in|Client|Prefix|Ping|Errors)' <<<"${status}"
grep -q '^Status: Connected' <<<"${status}"
grep -q '^Drop-in: Valid' <<<"${status}"
for path in / /?p=1 /wp-login.php /?s=hello '/?rest_route=/wp/v2/posts' /; do page -o /dev/null -w "ok ${path} %{http_code}\n" "http://127.0.0.1${path}"; done
for _ in 1 2 3; do wp post create --post_title=News --post_status=publish --quiet; done
[[ "$(page 'http://127.0.0.1/?rest_route=/wp/v2/posts' | grep -o '"title":{"rendered":"News"}' | wc -l)" == 3 ]]
echo 'ok a new post is seen at once'
wp cron event run --due-now --quiet
wp eval-file /check.php
# Off and on again: what was in Redis is still there, so it has to be emptied by hand.
choose disable-cache action=enable-cache
wp option update blogdescription changed
choose enable-cache action=disable-cache
if [[ "$(wp option get blogdescription)" == changed ]]; then echo 'nothing old is left: say so in the documentation'; exit 1; fi
choose flush-cache 'Object cache flushed\.'
[[ "$(page http://127.0.0.1/ | grep -c changed)" -gt 0 ]]
if grep -i NOPERM /tmp/debug.log | grep -v flushdb; then exit 1; fi
echo done
