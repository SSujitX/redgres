export const docArticleIds = ["using-search", "postgres-databases", "redis-keys", "redis-acl-users", "credentials"] as const;

export type DocArticleId = (typeof docArticleIds)[number];

export type DocArticle = {
  id: DocArticleId;
  title: string;
  /** One line for the list of articles: what the reader will be able to do. */
  summary: string;
  keywords: readonly string[];
};

export const docArticles: readonly DocArticle[] = [
  {
    id: "using-search",
    title: "Using search",
    summary: "Open a page, a database or a Redis user from the keyboard.",
    keywords: ["search", "palette", "keyboard", "navigation"],
  },
  {
    id: "postgres-databases",
    title: "PostgreSQL databases",
    summary: "Create, open, duplicate and remove project databases, and change their rows.",
    keywords: ["databases", "inspect", "tables", "rows", "edit", "delete"],
  },
  {
    id: "redis-keys",
    title: "Redis keys",
    summary: "See what your applications store in Redis, and correct it.",
    keywords: ["keys", "values", "expiry", "hash", "list", "stream"],
  },
  {
    id: "redis-acl-users",
    title: "Redis ACL users",
    summary: "Give each application its own Redis user and its own keys.",
    keywords: ["ACL", "username", "preset", "prefix"],
  },
  {
    id: "credentials",
    title: "Passwords and tickets",
    summary: "Where passwords are kept, and which ones you see only once.",
    keywords: ["credential", "ticket", "reveal", "rotate", "vault"],
  },
];

export function isDocArticleId(id: string): id is DocArticleId {
  return docArticles.some((article) => article.id === id);
}

export function lookupDoc(id: string): DocArticle | undefined {
  return docArticles.find((article) => article.id === id);
}
