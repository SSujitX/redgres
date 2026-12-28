/** What a Compose file needs so that a service reaches Redis. `default` keeps its other connections. */
export const composeLines = `services:
  app:
    networks: [default, redgres]

networks:
  redgres:
    external: true`;

/** The same for a container that runs. CONTAINER is its name. */
export const joinCommand = "docker network connect redgres CONTAINER";

/**
 * A network for one website. Redis answers there under the same name, because Docker knows a
 * container by its own name in every network. It is internal like the network redgres, so Redis
 * joins it without a restart.
 */
export const ownNetworkCommand = `docker network create --internal shop-redis
docker network connect shop-redis redgres-redis`;
