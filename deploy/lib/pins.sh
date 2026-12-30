#!/usr/bin/env bash
# Digest-pinned Redis images (same artifacts as ci.yml integration and internal/release/release.go).
# PostgreSQL, Docker and PgBouncer are packages; platform.sh says from where.
set -euo pipefail

redgres_redis_image_pin() {
  case "$1" in
    8.12)
      printf '%s\n' 'redis:8.12.2@sha256:1a83f8503a70bf0197c8a1dbf96a12ade5954714e9170955cc6e9159431b7a71'
      ;;
    8.8)
      printf '%s\n' 'redis:8.8.6@sha256:ef1f11f58200523aa62f1838b1e8021d13f3a451dfaafc18623e9ba21008bbf4'
      ;;
    8.2)
      printf '%s\n' 'redis:8.2.13@sha256:af882a19a8c1a631440473ac3442aa399d0c3440a8f2634e74f3e8926d8038a8'
      ;;
    *)
      redgres_die "unsupported redis series pin ${1}"
      ;;
  esac
}

# Installer-owned expert-tool images. Not COMPATIBILITY.md §6.
# The digests of the tags on 2026-12-26, as Docker Hub gives them to docker pull.
redgres_pgadmin_image_pin() {
  printf '%s\n' 'dpage/pgadmin4:9.20@sha256:be5b963a2c81bef2aef121e88d0258842b9594f096d83eb95ab6b11f071e1077'
}

redgres_redisinsight_image_pin() {
  printf '%s\n' 'redis/redisinsight:3.12.0@sha256:5a3015f1e220c8e3ffe9c4cab0677e118880a885ca584244fcc8c90a74b0e13f'
}

# PgBouncer has no pin: a server gets the newest package of the PostgreSQL project. This is the
# lowest version that Redgres was tested with (docs/COMPATIBILITY.md, section 2).
redgres_lowest_pgbouncer() {
  printf '%s\n' '1.26.2'
}

# ARG: VERSION of the package, such as 1.26.2-1.pgdg24.04+1
redgres_pgbouncer_is_tested() {
  local version="${1#*:}" lowest
  version="${version%%-*}" lowest="$(redgres_lowest_pgbouncer)"
  [[ "${version}" =~ ^[0-9]+(\.[0-9]+)+$ ]] || return 1
  [[ "$(printf '%s\n' "${lowest}" "${version}" | /usr/bin/sort -V | /usr/bin/head -n 1)" == "${lowest}" ]]
}

# What an amd64 server downloads for a pin: the layers of its manifest, in bytes. For the
# progress on the screen only; change it with the digest. ARGS: IMAGE
redgres_image_bytes() {
  case "$1" in
    *@sha256:1a83f8503a70bf0197c8a1dbf96a12ade5954714e9170955cc6e9159431b7a71) printf 58965420 ;;
    *@sha256:ef1f11f58200523aa62f1838b1e8021d13f3a451dfaafc18623e9ba21008bbf4) printf 54661930 ;;
    *@sha256:af882a19a8c1a631440473ac3442aa399d0c3440a8f2634e74f3e8926d8038a8) printf 52859241 ;;
    *@sha256:be5b963a2c81bef2aef121e88d0258842b9594f096d83eb95ab6b11f071e1077) printf 165847760 ;;
    *@sha256:5a3015f1e220c8e3ffe9c4cab0677e118880a885ca584244fcc8c90a74b0e13f) printf 406008320 ;;
    *) printf 0 ;;
  esac
}
