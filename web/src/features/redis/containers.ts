/** What a Compose file needs so that a service reaches Redis. `default` keeps its other connections. */
export const composeLines = `services:
  app:
    networks: [default, redgres]

networks:
  redgres:
    external: true`;

/** The same for a container that runs. CONTAINER is its name. */
export const joinCommand = "docker network connect redgres CONTAINER";
