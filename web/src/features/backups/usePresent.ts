import { useEffect, useState } from "react";
import { fetchPostgresDatabases } from "../../api/postgres";

/** The databases of this server, or null as long as nobody knows. A backup from another server can have others. */
export function usePresent(): string[] | null {
  const [names, setNames] = useState<string[] | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    fetchPostgresDatabases({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted && status === 200 && Array.isArray(body.databases) && body.truncated !== true) {
          setNames(body.databases.map(({ name }) => name ?? ""));
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, []);
  return names;
}
