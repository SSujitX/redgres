import { useEffect, useRef, useState } from "react";
import { errorMessage, isAnswer, type ApiErrorBody, type ApiResult } from "../../api/client";
import { beginsOf } from "../../api/backups";
import { beginSetupFile, fetchSetupFile, type SetupFile, type SetupFilePlace } from "../../api/setupFile";
import { fileSender, useFileSender, type Sending } from "../backups/fileSender";
import { amountIs } from "../backups/backupText";
import { plainSize } from "../server/words";
import { rememberUpload } from "./setupReload";

const askEvery = 2_000;
/** After a failure root can begin again, and that may take a while. */
const askSlowly = 10_000;
const answerWithin = 10_000;
/** The restore takes the file away and writes down that it has begun. Between the two the server knows neither. */
const goneAfter = 3;

const silent = "Redgres did not answer. Try it again.";

/** What every backup file begins with. Without this look a wrong file would be noticed after all of it was sent. */
const beginning = "age-encryption.org/v1";

/** What the server has of a file. `begins` is how it begins, as far as this page knows. */
type Here = { name: string; size: number; received: number; begins: string };

/**
 * `asking` waits for an answer about the file. `choosing` waits for the owner. While `following`, the server has all
 * of the file, and root does the rest. `over` means that another window took the file over, or that a day has passed.
 */
type Stage = "asking" | "choosing" | "sending" | "following" | "over";

export type SetupUpload = {
  stage: Stage;
  here: Here | null;
  /** How much of that file is on the server, also while it is sent. */
  arrived: number;
  sending: Sending | null;
  /** What the server says since it has all of the file. */
  server: SetupFile | null;
  /** How long it has not answered, in milliseconds. */
  silentFor: number;
  problem: string;
  /** There are no backups on this server at all. */
  missing: "" | "app_only" | "off";
  /** The name of the file that the server is asked about, whether it can take it. */
  offering: string;
  /** Another file than the one that is here. The owner is asked which one counts. */
  other: File | null;
  ask: () => void;
  choose: (file: File) => void;
  takeOther: () => void;
  keepFile: () => void;
  /** Stops sending. What has arrived stays on the server. */
  pause: () => void;
};

/** The server tells fewer of the first bytes than this page knows of its own file. */
function isSame(here: Here, file: File, begins: string): boolean {
  return here.name === file.name && here.size === file.size && atob(begins).startsWith(atob(here.begins));
}

/** How a sentence about the chosen file begins. Beside another one that is here, "this" would be that one. */
const subjectOf = (beside: boolean) => (beside ? "The other file" : "This file");

async function whyNoBackup(file: File, subject: string): Promise<string> {
  if (file.size === 0) {
    return `${subject} is empty.`;
  }
  const start = await file
    .slice(0, beginning.length)
    .arrayBuffer()
    .catch(() => null);
  if (start === null) {
    return `${subject} cannot be read by your browser.`;
  }
  return new TextDecoder().decode(start) === beginning ? "" : `${subject} is not a backup of Redgres.`;
}

/** Why the server did not take a file, when it is not the link. */
function refusal(body: ApiErrorBody, subject: string): string {
  const fields = body.error?.fields ?? {};
  if (fields.reason === "no_space") {
    return `${subject} needs ${plainSize(Number(fields.need_bytes))} on the server, and ${amountIs(Number(fields.free_bytes))} free.`;
  }
  if (fields.name) {
    return `${subject} has a name that the server cannot use. Give it a shorter one, without unusual characters.`;
  }
  return errorMessage(body, silent);
}

/**
 * The backup file that a new server gets from its first page, and what root then does with it. The key that the server
 * gave for the file is only in the memory of this page, like the setup link. `onRefused` hears when the link does not
 * work, or when a restore is under way already.
 */
export function useSetupFile(token: string, onRefused: (why: "refused" | "restoring") => void): SetupUpload {
  const upload = useFileSender();
  const place = useRef<SetupFilePlace | null>(null);
  const request = useRef<AbortController | null>(null);
  const [stage, setStage] = useState<Stage>("asking");
  const [here, setHere] = useState<Here | null>(null);
  const [server, setServer] = useState<SetupFile | null>(null);
  const [silentFor, setSilentFor] = useState(0);
  const [problem, setProblem] = useState("");
  const [missing, setMissing] = useState<SetupUpload["missing"]>("");
  /** Taken as soon as it is known what is here. */
  const [chosen, setChosen] = useState<File | null>(null);
  const [offering, setOffering] = useState("");
  const [other, setOther] = useState<File | null>(null);

  useEffect(
    () => () => {
      request.current?.abort();
      fileSender.forget();
    },
    [],
  );

  /**
   * Tells the server about a file. Without one the server says which file it has. `kept` is the one that is here and
   * stays when the server does not take the other.
   */
  async function begin(file: File | null, kept: Here | null = null) {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setStage("asking");
    setOffering(file?.name ?? "");
    setProblem("");
    const result = await beginSetupFile(token, file, controller.signal).catch(() => null);
    const begins = file ? await beginsOf(file) : (result?.body.begins ?? "");
    if (controller.signal.aborted) {
      return;
    }
    setOffering("");
    if (result?.status === 200 && result.body.key) {
      place.current = result.body;
      const { name = "", size_bytes: size = 0, received_bytes: received = 0 } = result.body;
      setHere({ name, size, received, begins });
      if (file) {
        send(file, received);
      } else if (received === size) {
        follow();
      } else {
        setStage("choosing");
      }
      return;
    }
    if (kept && kept.received === kept.size) {
      follow();
    } else {
      setStage("choosing");
    }
    const code = result?.body.error?.code;
    const reason = result?.body.error?.fields?.reason;
    if (result?.status === 404 && file === null) {
      place.current = null;
      setHere(null);
    } else if (code === "setup_link_invalid") {
      onRefused("refused");
    } else if (code === "operation_in_progress") {
      onRefused("restoring");
    } else if (reason === "app_only" || reason === "off") {
      setMissing(reason);
    } else {
      setProblem(result && isAnswer(result) ? refusal(result.body, subjectOf(kept !== null)) : silent);
    }
  }

  function send(file: File, received: number) {
    setOther(null);
    setProblem("");
    setStage("sending");
    rememberUpload("sending");
    fileSender.sendToNewServer({ ...place.current, received_bytes: received }, file);
  }

  function follow() {
    setHere((file) => file && { ...file, received: file.size });
    setServer(null);
    setStage("following");
    rememberUpload("sent");
  }

  /** The server does not have all of the file, whatever this page thought. */
  function waitForChoice(received: number, why: string) {
    setHere((file) => (received > 0 && file ? { ...file, received } : null));
    setProblem(why);
    setStage("choosing");
    rememberUpload(received > 0 ? "sending" : "");
  }

  // The sender is at the end, or cannot go on.
  const sending = upload.sending;
  const before = useRef(sending);
  useEffect(() => {
    const last = before.current;
    before.current = sending;
    if (stage !== "sending" || sending !== null || last === null) {
      return;
    }
    if (upload.error === null) {
      follow();
      return;
    }
    waitForChoice(last.received, upload.error.text);
    const controller = new AbortController();
    request.current = controller;
    // Why the server refused it, when it was more than this file.
    void fetchSetupFile(place.current?.key ?? "", controller.signal)
      .catch(() => null)
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result?.status === 403) {
          setProblem("");
          setStage("over");
        } else if (result?.status === 200 && result.body.account) {
          setProblem("There is an account on this server by now. Sign in, and upload the file under Backup and restore.");
        }
      });
  }, [sending, upload.error, stage]);

  const following = stage === "following";
  useEffect(() => {
    if (!following) {
      return;
    }
    let over = false;
    let timer = 0;
    let controller: AbortController | null = null;
    let quietFrom = 0;
    let gone = 0;

    async function look() {
      const asking = (controller = new AbortController());
      const limit = window.setTimeout(() => asking.abort(), answerWithin);
      const result = await fetchSetupFile(place.current?.key ?? "", asking.signal).catch(() => null);
      window.clearTimeout(limit);
      if (!over) {
        const wait = take(result);
        if (wait > 0) {
          timer = window.setTimeout(() => void look(), wait);
        }
      }
    }

    /** Returns when to ask again, or 0. */
    function take(result: ApiResult<Partial<SetupFile> & ApiErrorBody> | null): number {
      if (result?.status === 403) {
        setStage("over");
        return 0;
      }
      if (result?.status !== 200) {
        // The service restarts during a restore, and may be away for minutes.
        quietFrom ||= Date.now();
        setSilentFor(Date.now() - quietFrom);
        return result?.status === 429 ? askSlowly : askEvery;
      }
      quietFrom = 0;
      setSilentFor(0);
      const now = result.body as SetupFile;
      if (now.received_bytes < now.size_bytes) {
        gone += 1;
        if (gone < goneAfter) {
          return askEvery;
        }
        waitForChoice(now.received_bytes, "The file is not complete on the server any more. Choose it again.");
        return 0;
      }
      gone = 0;
      setServer(now);
      if (now.state === "done") {
        rememberUpload(!now.account ? "no-account" : now.parts.some(({ name }) => name === "account") ? "other-account" : "done");
      }
      return now.state === "done" ? 0 : now.state === "failed" ? askSlowly : askEvery;
    }

    void look();
    return () => {
      over = true;
      window.clearTimeout(timer);
      controller?.abort();
      setSilentFor(0);
    };
  }, [following]);

  const arrived = sending?.received ?? here?.received ?? 0;

  async function take(file: File) {
    const begins = await beginsOf(file);
    const same = here !== null && isSame(here, file, begins);
    const beside = !same && arrived > 0;
    const why = await whyNoBackup(file, subjectOf(beside));
    if (why) {
      setProblem(why);
    } else if (beside) {
      setOther(file);
    } else if (same && place.current) {
      // The key is good for longer than the link.
      setHere((known) => known && { ...known, begins });
      send(file, arrived);
    } else {
      void begin(file);
    }
  }

  const asking = stage === "asking";
  useEffect(() => {
    if (chosen && !asking) {
      setChosen(null);
      void take(chosen);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- one chosen file is taken once
  }, [chosen, asking]);

  return {
    stage,
    here,
    arrived,
    sending,
    server,
    silentFor,
    problem,
    missing,
    offering,
    other,
    ask: () => {
      if (asking || stage === "over" || place.current === null) {
        void begin(null);
      }
    },
    choose: setChosen,
    takeOther: () => {
      if (other) {
        const kept = here && { ...here, received: arrived };
        fileSender.forget();
        setHere(kept);
        setOther(null);
        void begin(other, kept);
      }
    },
    keepFile: () => setOther(null),
    pause: () => {
      if (sending) {
        waitForChoice(sending.received, "");
        rememberUpload("");
        fileSender.forget();
      }
    },
  };
}
