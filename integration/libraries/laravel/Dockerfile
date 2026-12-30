FROM composer:2.11.4@sha256:e9b7acaf51666397cca0df2e570b7e1bf01a3bb8154737244025b6e215baaa0e AS packages
WORKDIR /check
COPY composer.json ./
RUN composer update --quiet --no-interaction --no-scripts --ignore-platform-reqs --prefer-dist

FROM php:8.5.14-cli@sha256:71fd4f9b2dfdc0d9398a8f5ee2318c71d94cbc5c21c4bb5f74e1d5e38732a807
RUN docker-php-ext-install -j8 pcntl >/dev/null && pecl install redis-6.4.0 >/dev/null && docker-php-ext-enable redis
WORKDIR /check
COPY --from=packages /check/vendor vendor
COPY composer.json artisan check.php ./
COPY app app
COPY bootstrap bootstrap
RUN mkdir -p bootstrap/cache storage/framework/cache storage/framework/views storage/logs
# What stands in the file .env of a real application.
ENV APP_KEY=base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA= LOG_CHANNEL=stderr CACHE_STORE=redis QUEUE_CONNECTION=redis \
  QUEUE_FAILED_DRIVER=null REDIS_CLIENT=phpredis
CMD ["php", "check.php"]
