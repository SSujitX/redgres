import { useEffect, useState } from "react";
import { fetchAlerts, type Alerts, type AlertsAnswer } from "../../api/alerts";
import { loadMessage } from "../../api/client";

const missing = "the alerts cannot be shown";

/** What the owner is told, and where. Every change answers with all of it. */
export function useAlerts() {
  const [alerts, setAlerts] = useState<Alerts | null>(null);
  const [error, setError] = useState("");
  const [reads, setReads] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    fetchAlerts({ signal: controller.signal })
      .then((result) => {
        if (!controller.signal.aborted && !(result.status === 200 && keep(result.body))) {
          setError(loadMessage(result, missing));
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setError(loadMessage(null, missing));
        }
      });
    return () => controller.abort();
  }, [reads]);

  function keep(body: AlertsAnswer): boolean {
    if (!Array.isArray(body.ways)) {
      return false;
    }
    setAlerts(body as Alerts);
    return true;
  }

  return { alerts, error, keep, readAgain: () => setReads((count) => count + 1) };
}
