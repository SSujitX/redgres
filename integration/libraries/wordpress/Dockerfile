FROM wordpress:7.2.0-php8.5-apache@sha256:3c32072a5633d6bb7ecaa3ed81f55c340c591523ea72622e53a1c8ab9b4f0f07
ADD --checksum=sha256:9fa301a5a49818abc77f5a0c70656978487cefc53150c1abc3ac2562d733a161 https://github.com/wp-cli/wp-cli/releases/download/v3.0.1/wp-cli-3.0.1.phar /usr/local/bin/wp
ADD --checksum=sha256:3bb0655d810ade7d9f09bc5c59ba790ad9bc16619a042b5b97036d7747a9d26b https://downloads.wordpress.org/plugin/redis-cache.3.1.2.zip /redis-cache.zip
COPY check.sh check.php /
CMD ["bash", "/check.sh"]
