export type DomainEndpointKey = "console" | "db" | "rs" | "pgadmin" | "redis";

export type DomainEndpointDef = {
  key: DomainEndpointKey;
  title: string;
  description: string;
  routing: string;
  service: "postgres" | "redis" | null;
};

const tunneled = "Through Cloudflare, after sign-in";

export const DOMAIN_ENDPOINTS: DomainEndpointDef[] = [
  {
    key: "console",
    title: "Redgres console",
    description: "This console",
    routing: tunneled,
    service: null,
  },
  {
    key: "db",
    title: "PostgreSQL access",
    description: "For your apps, direct and pooled",
    routing: "Straight to this server, encrypted, once you open access",
    service: "postgres",
  },
  {
    key: "rs",
    title: "Redis connection",
    description: "Reserved for later",
    routing: "Reserved. Redis cannot be reached from outside in this version.",
    service: "redis",
  },
  {
    key: "pgadmin",
    title: "pgAdmin",
    description: "PostgreSQL in the browser",
    routing: tunneled,
    service: "postgres",
  },
  {
    key: "redis",
    title: "Redis Insight",
    description: "Redis in the browser",
    routing: tunneled,
    service: "redis",
  },
];
