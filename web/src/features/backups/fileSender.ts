import { useSyncExternalStore } from "react";
import { openFile, sendPiece, type FilePlace } from "../../api/backups";
import { errorMessage, isAnswer, subscribeCsrf } from "../../api/client";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";

/**
 * Sends a backup file to the server, one piece after the other, and asks for it to be opened when all of it is there.
 * It lives beside the pages, so that the owner can look at another one meanwhile. The file and both passwords are kept
 * here, in memory, and go with a reload, with the sign-out or as soon as the server has them.
 */

export type Sending = {
  name: string;
  size: number;
  received: number;
  /** The connection broke, and the next try comes by itself. */
  lost: boolean;
};

export type Upload = {
  sending: Sending | null;
  /** Why the last one did not get as far as being opened. */
  error: string;
};

type Job = {
  id: string;
  file: File;
  pieceBytes: number;
  filePassword: string;
  ownerPassword: string;
  csrf: string;
  controller: AbortController;
};

/** What the server takes at once, when it does not say. */
const usualPiece = 8 * 1024 * 1024;
const retryAfter = [1_000, 2_000, 5_000, 10_000];

const nothing: Upload = { sending: null, error: "" };

class FileSender {
  private upload = nothing;
  private job: Job | null = null;
  private readonly listeners = new Set<() => void>();
  private stopListening = () => {};

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.upload;

  private set(upload: Upload) {
    this.upload = upload;
    this.listeners.forEach((listener) => listener());
  }

  /** `place` is what the server answered when it was told about the file. */
  send(place: FilePlace, file: File, filePassword: string, ownerPassword: string, csrf: string) {
    this.forget();
    const job: Job = {
      id: place.id ?? "",
      file,
      pieceBytes: place.piece_bytes || usualPiece,
      filePassword,
      ownerPassword,
      csrf,
      controller: new AbortController(),
    };
    this.job = job;
    const stopCsrf = subscribeCsrf((next) => {
      job.csrf = next;
    });
    window.addEventListener("beforeunload", askBeforeLeaving);
    this.stopListening = () => {
      stopCsrf();
      window.removeEventListener("beforeunload", askBeforeLeaving);
    };
    void this.run(job, place.received_bytes ?? 0);
  }

  /** Stops, and keeps nothing: not the file, not the passwords, not why the last one failed. */
  forget() {
    this.end("");
  }

  private end(error: string) {
    this.job?.controller.abort();
    this.job = null;
    this.stopListening();
    this.stopListening = () => {};
    if (this.upload.sending !== null || this.upload.error !== error) {
      this.set({ sending: null, error });
    }
  }

  private async run(job: Job, from: number) {
    const { file, controller } = job;
    const { signal } = controller;
    let received = from;
    let misses = 0;
    const show = (lost: boolean) => this.set({ sending: { name: file.name, size: file.size, received, lost }, error: "" });
    show(false);

    while (received < file.size) {
      const piece = await file
        .slice(received, received + job.pieceBytes)
        .arrayBuffer()
        .catch(() => null);
      if (signal.aborted) {
        return;
      }
      if (piece === null) {
        this.end("The file cannot be read any more. Choose it again.");
        return;
      }
      const result = await sendPiece(job.id, received, piece, job.csrf, signal).catch(() => null);
      if (signal.aborted) {
        return;
      }
      const has = Number(result?.body.received_bytes ?? result?.body.error?.fields?.received_bytes ?? NaN);
      if (result && (result.status === 200 || result.status === 409) && has >= 0 && has !== received) {
        received = has;
        misses = 0;
        show(false);
      } else if (result && isAnswer(result) && result.status >= 400 && result.status < 500 && result.status !== 409 && result.status !== 429) {
        this.end(
          result.status === 404
            ? "The server does not have the first part of the file any more. Choose it again."
            : errorMessage(result.body, "The server did not take the file."),
        );
        return;
      } else {
        show(true);
        await pause(retryAfter[Math.min(misses, retryAfter.length - 1)], signal);
        misses += 1;
        if (signal.aborted) {
          return;
        }
      }
    }
    await this.open(job, show);
  }

  private async open(job: Job, show: (lost: boolean) => void) {
    const { signal } = job.controller;
    for (let misses = 0; ; misses += 1) {
      const result = await openFile(job.id, job.filePassword, job.ownerPassword, job.csrf, signal).catch(() => null);
      if (signal.aborted) {
        return;
      }
      if (result && isAnswer(result)) {
        const code = result.body.error?.code;
        // An answer that was lost: the server has begun already, or it is through.
        const begun = result.status === 202 || (misses > 0 && (code === "operation_in_progress" || result.status === 404));
        this.end(begun ? "" : openProblem(code, result.body));
        return;
      }
      show(true);
      await pause(retryAfter[Math.min(misses, retryAfter.length - 1)], signal);
      if (signal.aborted) {
        return;
      }
    }
  }
}

function openProblem(code: string | undefined, body: Parameters<typeof errorMessage>[0]): string {
  return code === "reauth_required" ? wrongOwnerPassword : errorMessage(body, "The server did not begin to open the file.");
}

function askBeforeLeaving(event: BeforeUnloadEvent) {
  event.preventDefault();
}

/** Until then, or until the browser says that the network is back. */
function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const done = () => {
      window.clearTimeout(timer);
      window.removeEventListener("online", done);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = window.setTimeout(done, ms);
    window.addEventListener("online", done);
    signal.addEventListener("abort", done);
  });
}

export const fileSender = new FileSender();

export function useFileSender(): Upload {
  return useSyncExternalStore(fileSender.subscribe, fileSender.snapshot);
}
