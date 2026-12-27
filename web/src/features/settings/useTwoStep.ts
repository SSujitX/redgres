import { useEffect, useState } from "react";
import { fetchTwoStep, type TwoStep } from "../../api/auth";
import { loadMessage } from "../../api/client";

/** Whether the second step of the sign-in is on. */
export function useTwoStep() {
  const [state, setState] = useState<TwoStep | null>(null);
  const [error, setError] = useState("");
  const [asked, setAsked] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const failed = (result: Parameters<typeof loadMessage>[0]) => {
      setState(null);
      setError(loadMessage(result, "this page cannot say whether the second step is on"));
    };
    fetchTwoStep(controller.signal).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200 && typeof result.body.on === "boolean") {
          setState(result.body);
          setError("");
        } else {
          failed(result);
        }
      },
      () => {
        if (!controller.signal.aborted) {
          failed(null);
        }
      },
    );
    return () => controller.abort();
  }, [asked]);

  return {
    state,
    error,
    readAgain() {
      setError("");
      setAsked((count) => count + 1);
    },
  };
}
