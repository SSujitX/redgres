import { useSyncExternalStore } from "react";
import { openFile, sendPiece, type FilePlace } from "../../api/backups";
import { errorMessage, isAnswer, subscribeCsrf, type ApiResult } from "../../api/client";
import { sendSetupPiece, type SetupFilePlace } from "../../api/setupFile";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import { restoreReason, type Reason } from "./backupText";

/**
 * Sends a backup file to the server, one piece after the other, and asks for it to be opened when all of it is there.
 * It lives beside the pages, so that the owner can look at another one meanwhile. The file and both passwords are kept
 * here, in memory, and go with a reload, with the sign-out or as soon as the server has them.
 */

export type Sending = {
  name: string;
  size: number;
  received: number;
  /** Why it stands still. The next try comes by itself. */
  trouble: "" | "lost" | "refused";
};

export type Upload = {
  sending: Sending | null;
  /** Why the last one did not get as far as being opened. */
  error: Reason | null;
};

type Job = {
  id: string;
  file: File;
  pieceBytes: number;
  filePassword: string;
  ownerPassword: string;
  csrf: string;
  /** Of the first page of a new server, which has no session. Its file is opened on the server, so nothing follows. */
  key: string;
  controller: AbortController;
};

/** What the server takes at once, when it does not say. */
const usualPiece = 8 * 1024 * 1024;
const smallestPiece = 256 * 1024;
/** The server waits two minutes for a piece. One that took longer than this and is lost would not arrive the next time either. */
const slowPiece = 60_000;
/** So often a piece may break off on its way, one time after the other. */
const mostBroken = 5;
const retryAfter = [1_000, 2_000, 5_000, 10_000];

const nothing: Upload = { sending: null, error: null };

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
    this.begin(place, file, { filePassword, ownerPassword, csrf, key: "" });
  }

  /** The same for a new server, whose page has a key in place of a session. */
  sendToNewServer(place: SetupFilePlace, file: File) {
    this.begin(place, file, { filePassword: "", ownerPassword: "", csrf: "", key: place.key ?? "" });
  }

  private begin(place: FilePlace, file: File, secrets: Pick<Job, "filePassword" | "ownerPassword" | "csrf" | "key">) {
    this.forget();
    const job: Job = {
      id: place.id ?? "",
      file,
      pieceBytes: place.piece_bytes || usualPiece,
      ...secrets,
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
    this.end(null);
  }

  private end(error: Reason | null) {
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
    let broken = 0;
    const show = (trouble: Sending["trouble"]) => this.set({ sending: { name: file.name, size: file.size, received, trouble }, error: null });
    show("");

    while (received < file.size) {
      const piece = await file
        .slice(received, received + job.pieceBytes)
        .arrayBuffer()
        .catch(() => null);
      if (signal.aborted) {
        return;
      }
      if (piece === null) {
        this.end({ text: "Your browser cannot read the file any more." });
        return;
      }
      const begun = Date.now();
      const answer = job.key ? sendSetupPiece(job.key, received, piece, signal) : sendPiece(job.id, received, piece, job.csrf, signal);
      const result = await answer.catch(() => null);
      if (signal.aborted) {
        return;
      }
      const has = Number(result?.body.received_bytes ?? result?.body.error?.fields?.received_bytes ?? NaN);
      if (result && (result.status === 200 || result.status === 409) && has >= 0 && has !== received) {
        received = has;
        misses = 0;
        broken = 0;
        show("");
        continue;
      }
      broken = brokeOff(result) ? broken + 1 : 0;
      const end = result && isAnswer(result) ? whyOver(result, broken) : null;
      if (end) {
        this.end(end);
        return;
      }
      if (Date.now() - begun > slowPiece) {
        job.pieceBytes = Math.max(smallestPiece, Math.floor(job.pieceBytes / 2));
      }
      show(result && isAnswer(result) && broken === 0 ? "refused" : "lost");
      await pause(retryAfter[Math.min(misses, retryAfter.length - 1)], signal);
      misses += 1;
      if (signal.aborted) {
        return;
      }
    }
    if (job.key) {
      this.end(null);
    } else {
      await this.open(job, show);
    }
  }

  private async open(job: Job, show: (trouble: Sending["trouble"]) => void) {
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
        this.end(begun ? null : { text: openProblem(code, result.body) });
        return;
      }
      show("lost");
      await pause(retryAfter[Math.min(misses, retryAfter.length - 1)], signal);
      if (signal.aborted) {
        return;
      }
    }
  }
}

/** The line broke in the middle of a piece, which is the only thing the server calls wrong without saying what. */
function brokeOff(result: ApiResult<FilePlace> | null): boolean {
  return result?.status === 400 && result.body.error?.fields === undefined;
}

/** Why it makes no sense to send this piece again, or null when the server can take it later. */
function whyOver({ status, body }: ApiResult<FilePlace>, broken: number): Reason | null {
  const { reason, need_bytes, free_bytes } = body.error?.fields ?? {};
  if (status === 409 && reason) {
    return restoreReason(reason, { need_bytes: Number(need_bytes) || 0, free_bytes: Number(free_bytes) || 0 });
  }
  if (status < 400 || status >= 500 || status === 409 || status === 429 || (broken > 0 && broken < mostBroken)) {
    return null;
  }
  if (broken > 0) {
    return { text: "Your connection breaks off again and again." };
  }
  return { text: status === 404 ? "The server does not have the first part of the file any more." : errorMessage(body, "The server did not take the file.") };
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
