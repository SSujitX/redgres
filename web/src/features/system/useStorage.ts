import { useEffect, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchStorage, type Storage } from "../../api/storage";

const missing = "the sizes on the disk cannot be shown";

export type StorageAnswer = {
  /** The last answer. It stays when reading it again fails. */
  storage: Storage | null;
  error: string;
  readAgain: () => void;
  /** Shows what was just saved, and counts again what is left. */
  saved: (change: { limit_mb: number } | { keep_days: number }) => void;
};

/** What is on the disk, and how much of the logs and records stays. */
export function useStorage(refreshNonce = 0): StorageAnswer {
  const [storage, setStorage] = useState<Storage | null>(null);
  const [error, setError] = useState("");
  const [reads, setReads] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    fetchStorage({ signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        const { disk = null, logs, audit } = result.body;
        if (result.status === 200 && logs && audit) {
          setStorage({ disk, logs, audit });
          setError("");
        } else {
          setError(loadMessage(result, missing));
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setError(loadMessage(null, missing));
        }
      });
    return () => controller.abort();
  }, [refreshNonce, reads]);

  return {
    storage,
    error,
    readAgain: () => setReads((count) => count + 1),
    saved: (change) => {
      setStorage((now) => {
        if (!now) {
          return now;
        }
        return "limit_mb" in change
          ? { ...now, logs: { ...now.logs, ...change } }
          : { ...now, audit: { ...now.audit, ...change } };
      });
      setReads((count) => count + 1);
    },
  };
}
