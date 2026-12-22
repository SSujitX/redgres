export type DomainEndpointKey = "console" | "db" | "rs" | "pgadmin" | "redis";

export type DomainEndpointDef = {
  key: DomainEndpointKey;
  title: string;
  description: string;
  routing: string;
  service: "postgres" | "redis" | null;
  placeholder: string;
};

const tunneled = "Through Cloudflare, after sign-in";

export const DOMAIN_ENDPOINTS: DomainEndpointDef[] = [
  {
    key: "console",
    title: "Redgres console",
    description: "This panel",
    routing: tunneled,
    service: null,
    placeholder: "console.example.com",
  },
  {
    key: "db",
    title: "PostgreSQL access",
    description: "For your apps, direct and pooled",
    routing: "Straight to this server, encrypted",
    service: "postgres",
    placeholder: "db.example.com",
  },
  {
    key: "rs",
    title: "Redis connection",
    description: "Reserved: public Redis is not enabled in this release",
    routing: "Reserved: public Redis is not enabled in this release",
    service: "redis",
    placeholder: "rs.example.com",
  },
  {
    key: "pgadmin",
    title: "pgAdmin",
    description: "PostgreSQL in the browser",
    routing: tunneled,
    service: "postgres",
    placeholder: "pgadmin.example.com",
  },
  {
    key: "redis",
    title: "Redis Insight",
    description: "Redis in the browser",
    routing: tunneled,
    service: "redis",
    placeholder: "redis.example.com",
  },
];
