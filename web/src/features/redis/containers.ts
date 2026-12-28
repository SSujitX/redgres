/**
 * A network for one website, with only its containers and Redis on it. Containers that share one
 * reach each other, and what they send to Redis is not encrypted. The name comes from the user of
 * Redis, whose name Docker and Compose both take. Redis answers there as `redgres-redis`, because
 * Docker knows a container by its own name in every network. The network is internal like the one
 * of Redgres, so Redis joins it without a restart.
 */
const networkOf = (website: string) => `${website}-redis`;

/** Makes it, once for each website. */
export const ownNetworkCommand = (website: string) => `docker network create --internal ${networkOf(website)}
docker network connect ${networkOf(website)} redgres-redis`;

/** What a Compose file needs so that a service is on it. `default` keeps its other connections. */
export const composeLines = (website: string) => `services:
  app:
    networks: [default, ${networkOf(website)}]

networks:
  ${networkOf(website)}:
    external: true`;

/** The same for a container that runs. CONTAINER is its name. */
export const joinCommand = (website: string) => `docker network connect ${networkOf(website)} CONTAINER`;
