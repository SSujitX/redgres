/**
 * A network for one website, with only its containers and Redis on it. Containers that share one
 * reach each other, and what they send to Redis is not encrypted. The name comes from the user of
 * Redis, whose name Docker and Compose both take. Redis answers there as `redgres-redis`, because
 * Docker knows a container by its own name in every network. The network is internal like the one
 * of Redgres, so Redis joins it without a restart.
 */
const networkOf = (website: string) => `${website}-redis`;

/**
 * The addresses of that network, 29 containers beside Redis. Docker by itself has ranges for 31
 * networks only, and each project of Compose takes one, so with 15 websites none would be left.
 * The name decides which of the 131,072 ranges of 10.64.0.0/10 it is: always the same one for a
 * website, and practically never that of another. Docker refuses one that is taken.
 */
export function rangeOf(website: string) {
  let hash = 0x811c9dc5;
  for (const letter of website) hash = Math.imul(hash ^ letter.charCodeAt(0), 0x01000193);
  const range = ((hash >>> 15) ^ hash) & 0x1ffff;
  return `10.${64 + (range >> 11)}.${(range >> 3) & 255}.${(range & 7) * 32}/27`;
}

/** Makes the network, once for each website. */
export const ownNetworkCommand = (website: string) => `docker network create --internal --subnet ${rangeOf(website)} ${networkOf(website)}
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
