import { useEffect, useRef, useState, type ReactNode } from "react";
import { fetchBackupStatus } from "../../api/backup";
import {
  forgetFile,
  runBackup,
  stopRun,
  type Backup,
  type BackupFile,
  type BackupRun,
  type Backups,
  type Kept,
  type RestoreRequest,
  type RestoreRun,
} from "../../api/backups";
import { errorMessage } from "../../api/client";
import CopyCommand from "../../components/CopyCommand";
import { repair } from "../server/MissingHelper";
import { sinceThen } from "../server/words";
import BackupFacts, { FactsSkeleton, KeepingText } from "./BackupFacts";
import BackupList from "./BackupList";
import { BroughtIn, Said, WayButton, type Go } from "./BackupParts";
import { isAllSaved, isKnown, momentIn, outsideOf, warningOf } from "./backupText";
import CopiesCard from "./CopiesCard";
import DownloadDialog from "./DownloadDialog";
import FilePanel from "./FilePanel";
import { fileSender, useFileSender, type Sending } from "./fileSender";
import { fileTaker, isOpen, useFileTaker } from "./fileTaker";
import { DeletedList, KeptList } from "./LeftBehind";
import OpenFileDialog from "./OpenFileDialog";
import RestoreDialog, { type RestoreStart } from "./RestoreDialog";
import { BackupRunPanel, OpenedPanel, RestoreRunPanel, TakingPanel } from "./RunPanels";
import ScheduleDialog from "./ScheduleDialog";
import { nextText, offText } from "./scheduleText";
import { DeleteBackupDialog, DeleteKeptDialog, ExchangeDialog, MakeRoomDialog } from "./SmallDialogs";
import { isRecent, runs, useBackups, type Taken } from "./useBackups";
import { useKeptFocus } from "./useKeptFocus";

type BackupsPageProps = Go & { csrf: string };

type Open =
  | { kind: "restore"; start: RestoreStart }
  | { kind: "download"; backup: Backup }
  | { kind: "delete"; backup: Backup }
  | { kind: "exchange"; kept: Kept }
  | { kind: "delete-kept"; kept: Kept }
  | { kind: "file" }
  | { kind: "schedule" }
  | { kind: "room"; room: NonNullable<Backups["room"]>; goes: Backup[] };

const notStarted = "The server did not take the request, so no backup was made.";
const notStopped = "The server did not take the request. It goes on.";
/** An opened file stays for a week, which says when it was opened. */
const openedLife = 7 * 86_400_000;

/** What can be brought back, how to take it away, and what happens to it now. */
export default function BackupsPage({ csrf, onNavigate, onOpenUpdates, onSelectArticle, onSelectDatabase }: BackupsPageProps) {
  const go: Go = { onNavigate, onOpenUpdates, onSelectArticle, onSelectDatabase };
  const [isTaking, setIsTaking] = useState(false);
  const { backups: server, error, silentSince, look, accept, isNews } = useBackups(isTaking);
  const taking = useFileTaker(server?.downloaded ?? null);
  const upload = useFileSender();
  const [open, setOpen] = useState<Open | null>(null);
  const [problem, setProblem] = useState({ text: "", during: "" });
  const [starting, setStarting] = useState(false);
  const [stopping, setStopping] = useState("");
  /** Somebody pressed the button during the pause. */
  const [tooEarly, setTooEarly] = useState(false);
  /** The server opened a file, and it had that backup already. */
  const [hadIt, setHadIt] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const pageRef = useRef<HTMLElement>(null);
  const backup = server?.backup ?? null;
  const restore = server?.restore ?? null;
  const backing = runs(backup);
  const restoring = runs(restore);
  const copiedAt = useCopied(backup?.ended_at ?? null);
  useKeptFocus(pageRef);

  /** What happens on the server right now. A complaint about it is over when this changes. */
  const during = `${backup?.id} ${backing} ${restore?.id} ${restoring}`;
  const complain = (text: string) => setProblem({ text, during });

  useEffect(() => setIsTaking(isOpen(taking)), [taking]);

  // The whole file is there, and the server begins to check it, or something ended it. It knows more than this page.
  const sent = useRef(upload.sending);
  useEffect(() => {
    const before = sent.current;
    sent.current = upload.sending;
    if (before && !upload.sending) {
      if (!upload.error) {
        accept({ file: arrived(before) });
      }
      look();
    }
  }, [upload, accept, look]);

  const file = server?.file ?? null;
  /** The backups that came from files when the server began to open another one. */
  const filesBefore = useRef<string[] | null>(null);
  useEffect(() => {
    if (server === null) {
      return;
    }
    const fromFiles = server.backups.filter(({ by }) => by === "file").map(({ id }) => id);
    if (server.file) {
      filesBefore.current = server.file.state === "opening" ? (filesBefore.current ?? fromFiles) : null;
      setHadIt(false);
    } else if (filesBefore.current) {
      setHadIt(fromFiles.every((id) => filesBefore.current?.includes(id)));
      filesBefore.current = null;
    }
  }, [server]);

  function ask(next: Open, from: HTMLElement) {
    opener.current = from;
    setOpen(next);
  }

  /** The page shows at once what the server has just taken. */
  function began(taken: Taken) {
    setOpen(null);
    complain("");
    accept(taken);
    showTop();
  }

  /** What runs stands at the top, and the focus leaves a window for there and not for a button far below. */
  function showTop() {
    opener.current = pageRef.current;
    window.scrollTo({ top: 0 });
  }

  /** Others may have to go for it, and then the owner reads first which. */
  function askForBackup(from: HTMLElement) {
    if (server === null || starting || backing || restoring) {
      return;
    }
    if (server.nextFrom > Date.now()) {
      setTooEarly(true);
      return;
    }
    const goes = server.backups.filter(({ id }) => server.room?.goes.includes(id));
    if (server.room && goes.length > 0) {
      ask({ kind: "room", room: server.room, goes }, from);
    } else {
      void backUp();
    }
  }

  async function backUp() {
    setStarting(true);
    complain("");
    const result = await runBackup(csrf).catch(() => null);
    setStarting(false);
    if (result?.status === 202 && result.body.id) {
      began({ backup: newBackup(result.body.id) });
      return;
    }
    if (result?.body.error?.fields?.wait_seconds) {
      setTooEarly(true);
    } else if (result?.body.error?.code !== "operation_in_progress") {
      // What is in progress stands on the page after the next answer.
      complain(errorMessage(result?.body ?? {}, notStarted));
    }
    look();
  }

  async function stop(id: string) {
    setStopping(id);
    complain("");
    const result = await stopRun(id, csrf).catch(() => null);
    if (result?.status !== 202) {
      setStopping("");
      // It has ended meanwhile, and the next answer says how.
      complain(result?.status === 409 ? "" : errorMessage(result?.body ?? {}, notStopped));
    }
    look();
  }

  /** What the server has of the file goes too. */
  async function forget() {
    fileSender.forget();
    const id = server?.file?.id;
    accept({ file: null });
    if (id) {
      await forgetFile(id, csrf).catch(() => null);
    }
    look();
  }

  if (server === null) {
    return (
      <article ref={pageRef} className="backup-page" tabIndex={-1}>
        <PageHead sentence={error ? unknown : usual}>
          <BackUpButton waits onPress={() => {}} />
        </PageHead>
        {error ? (
          <p className="form-warning" role="alert">
            {error}
          </p>
        ) : (
          <>
            <p className="visually-hidden" role="status">
              Loading the backups.
            </p>
            <FactsSkeleton />
          </>
        )}
      </article>
    );
  }

  if (server.problem === "app_only" || server.problem === "off") {
    return (
      <article ref={pageRef} className="backup-page" tabIndex={-1}>
        {server.problem === "app_only" ? (
          <PageHead sentence="This server has only the application of Redgres. Its databases are elsewhere, so back them up there." />
        ) : (
          <>
            <PageHead sentence="Backups are not set up on this server, so its data cannot be restored after a loss." />
            <Repair />
          </>
        )}
      </article>
    );
  }

  const known = { ...server, backups: server.backups.filter(isKnown) };
  const { backups, kept, deleted, schedule } = known;
  const helpless = server.problem === "job_missing";
  const told = backup !== null && (backing || isNews(backup));
  const timerMissing = !helpless && schedule === null;
  const warning = helpless || timerMissing ? null : warningOf(known, told);
  const complaint = problem.during === during ? problem.text : "";
  const saved = schedule?.next_at ? usual : byHand;
  const lead = isAllSaved(known) ? saved : unknown;
  const firstOne = schedule?.next_at ? `The first one runs ${nextText(schedule)}, or make one now.` : `${offText(schedule)}, so make one now.`;
  const paused = tooEarly && server.nextFrom > Date.now();
  const opened = backups.find(({ by, until }) => by === "file" && until !== null && isRecent(Date.parse(until) - openedLife));
  const download = (one: Backup, from: HTMLElement) => ask({ kind: "download", backup: one }, from);
  const waitsForDownload = taking?.state === "sending";
  const outside = outsideOf(backups);
  const chooseFile = (from: HTMLElement) => ask({ kind: "file" }, from);
  const askToRestore = (start: RestoreStart, from: HTMLElement) => {
    // PostgreSQL can have come back meanwhile, or the room can have changed.
    look();
    ask({ kind: "restore", start }, from);
  };
  const dialog = { csrf, returnFocusRef: opener, onOutdated: look, onCancel: () => setOpen(null) };

  return (
    <article ref={pageRef} className="backup-page" tabIndex={-1}>
      <PageHead sentence={helpless ? "Backups do not run on this server right now." : paused ? pauseText(server.nextFrom, backup) : lead}>
        {helpless ? null : <BackUpButton waits={starting || backing || restoring} onPress={askForBackup} />}
      </PageHead>

      {complaint || error ? (
        <p className="form-warning" role="alert">
          {complaint || error}
        </p>
      ) : null}
      {helpless ? (
        <div className="form-warning">
          <p role="alert">The helper for backups is missing. Nothing is saved, and nothing can be restored.</p>
          <Repair />
        </div>
      ) : null}
      {timerMissing ? (
        <div className="form-warning">
          <p role="alert">The timer for automatic backups is missing. Nothing is backed up by itself.</p>
          <Repair />
        </div>
      ) : null}
      {backup && told ? (
        <BackupRunPanel
          key={backup.id}
          run={backup}
          backups={backups}
          usualSeconds={server.usual_seconds}
          silentSince={silentSince}
          stopping={stopping === backup.id}
          onStop={(id) => void stop(id)}
          waits={waitsForDownload}
          onDownload={download}
          go={go}
        />
      ) : null}
      {restore && (restoring || isNews(restore)) ? (
        <RestoreRunPanel
          key={restore.id}
          run={restore}
          now={known}
          silentSince={silentSince}
          stopping={stopping === restore.id}
          onStop={(id) => void stop(id)}
          go={go}
        />
      ) : null}
      {taking && (isOpen(taking) || isRecent(Date.parse(taking.endedAt ?? ""))) ? (
        <TakingPanel taking={taking} onAgain={(from) => download(taking.backup, from)} onHide={() => fileTaker.forget()} onOpenFile={chooseFile} />
      ) : null}
      <FilePanel
        upload={upload}
        file={file}
        silentSince={silentSince}
        busy={helpless}
        go={go}
        onChoose={chooseFile}
        onStop={() => fileSender.forget()}
        onForget={() => void forget()}
      />
      {(opened || hadIt) && !file && !upload.sending && !upload.error ? <OpenedPanel backup={hadIt ? undefined : opened} /> : null}
      {warning ? (
        <p className="form-warning" role="status">
          <Said text={warning.text} />
          <WayButton way={warning.way} go={go} />
        </p>
      ) : null}

      <BackupFacts
        backups={backups}
        downloaded={server.downloaded}
        overdue={server.overdue}
        schedule={schedule}
        copiedAt={copiedAt}
        copies={server.copies}
        helpless={helpless}
        waits={waitsForDownload}
        onDownload={download}
        onSchedule={(from) => ask({ kind: "schedule" }, from)}
      />

      {kept.length > 0 ? (
        <KeptList
          kept={kept}
          waits={restoring}
          readOnly={helpless}
          onOpen={onSelectDatabase}
          onExchange={(one, from) => ask({ kind: "exchange", kept: one }, from)}
          onDelete={(one, from) => ask({ kind: "delete-kept", kept: one }, from)}
        />
      ) : null}

      {server.copies && !helpless ? (
        <CopiesCard copies={server.copies} backups={backups} outside={outside} csrf={csrf} go={go} look={look} accept={accept} />
      ) : null}

      <section className="care-section" aria-labelledby="backup-list">
        <div className="care-head">
          <h2 id="backup-list" tabIndex={-1}>
            On this server
          </h2>
          {helpless ? null : (
            <button
              type="button"
              className="text-button"
              aria-disabled={upload.sending !== null || undefined}
              onClick={(event) => upload.sending || chooseFile(event.currentTarget)}
            >
              Upload a backup
            </button>
          )}
        </div>
        {outside.length > 0 ? (
          <p className="backup-outside">
            <BroughtIn names={outside} lacking={server.copies?.on ? "A download and a copy away from this server are" : "A download is"} go={go} />
          </p>
        ) : null}
        {backups.length > 0 ? (
          <BackupList
            backups={backups}
            onlyDownload={helpless}
            waits={{ restore: restoring, download: waitsForDownload, remove: backing || restoring }}
            onRestore={(one, from) => askToRestore({ backupId: one.id }, from)}
            onDownload={download}
            onDelete={(one, from) => ask({ kind: "delete", backup: one }, from)}
          />
        ) : (
          <p className="empty-state">
            There is no backup yet.
            {backing ? " The first one is being made." : helpless || server.overdue ? "" : ` ${firstOne}`}
          </p>
        )}
        <div className="backup-notes">
          {backups.length > 0 ? (
            <p>
              <KeepingText backups={backups} room={server.room} keepDays={server.keep_days} several={(schedule?.next_at && schedule.every > 0) || false} />
            </p>
          ) : null}
          <p>Not in a backup: files that your applications keep on this server.</p>
          <p>
            Moving to another server?{" "}
            <button type="button" className="link-button" onClick={() => onSelectArticle("move-server")}>
              How it works
            </button>
          </p>
        </div>
      </section>

      {deleted.length > 0 ? (
        <DeletedList deleted={deleted} waits={restoring} readOnly={helpless} onBringBack={(database, from) => askToRestore({ database }, from)} />
      ) : null}

      {open?.kind === "restore" ? (
        <RestoreDialog
          {...dialog}
          now={known}
          start={open.start}
          go={go}
          onStarted={(id, request, from) => began({ restore: newRestore(id, request, from) })}
          onStopBackup={backup && backing && stopping !== backup.id ? () => void stop(backup.id) : undefined}
        />
      ) : null}
      {open?.kind === "download" ? (
        <DownloadDialog
          {...dialog}
          backup={open.backup}
          running={waitsForDownload}
          go={go}
          onReady={(ticket) => {
            setOpen(null);
            showTop();
            void fileTaker.take(open.backup, ticket, server.downloaded);
          }}
        />
      ) : null}
      {open?.kind === "room" ? (
        <MakeRoomDialog
          {...dialog}
          room={open.room}
          goes={open.goes}
          onStarted={(id) => began({ backup: newBackup(id) })}
          onKeepAll={() => {
            setOpen(null);
            void backUp();
          }}
        />
      ) : null}
      {open?.kind === "delete" ? (
        <DeleteBackupDialog
          {...dialog}
          backup={open.backup}
          onDeleted={() => {
            accept({ backups: server.backups.filter(({ id }) => id !== open.backup.id) });
            opener.current = pageRef.current;
            setOpen(null);
            look();
          }}
        />
      ) : null}
      {open?.kind === "exchange" ? (
        <ExchangeDialog {...dialog} kept={open.kept} all={kept} onStarted={(id) => began({ restore: newKeptRun(id, "exchange", open.kept) })} />
      ) : null}
      {open?.kind === "delete-kept" ? (
        <DeleteKeptDialog {...dialog} kept={open.kept} onStarted={(id) => began({ restore: newKeptRun(id, "delete", open.kept) })} />
      ) : null}
      {open?.kind === "file" ? (
        <OpenFileDialog
          {...dialog}
          file={file}
          go={go}
          onStarted={(now) => {
            if (!isOpen(taking)) {
              fileTaker.forget();
            }
            began({ file: now });
          }}
        />
      ) : null}
      {open?.kind === "schedule" && schedule ? (
        <ScheduleDialog
          {...dialog}
          schedule={schedule}
          keepDays={server.keep_days}
          size={backups.find(({ by }) => by !== "file")?.size_bytes ?? 0}
          onSaved={(chosen) => {
            setOpen(null);
            accept(chosen);
            // Whether a backup is overdue goes by the schedule too.
            look();
          }}
        />
      ) : null}
    </article>
  );
}

const usual = "Redgres saves everything by itself and proves that it can be restored.";
const unknown = "What is saved on this server, and how to bring it back.";
const byHand = "Redgres saves everything when asked and proves that it can be restored.";

function PageHead({ sentence, children }: { sentence: string; children?: ReactNode }) {
  return (
    <header className="page-header">
      <div className="page-header-row">
        <div className="page-header-copy">
          <h1>Backup and restore</h1>
          <p role="status">{sentence}</p>
        </div>
        {children}
      </div>
    </header>
  );
}

/** It stands there from the start, because it would push the page down on a phone when it came later. */
function BackUpButton({ waits, onPress }: { waits: boolean; onPress: (opener: HTMLElement) => void }) {
  return (
    <button type="button" className="primary-button" aria-disabled={waits || undefined} onClick={(event) => onPress(event.currentTarget)}>
      Back up now
    </button>
  );
}

function Repair() {
  return (
    <>
      <p>Installing the same version of Redgres again adds what is missing. Your data and settings stay.</p>
      <CopyCommand text={repair} label="Copy the command that installs it again" />
    </>
  );
}

function pauseText(nextFrom: number, last: BackupRun | null): string {
  const next = momentIn(new Date(nextFrom).toISOString()).replace(/^today, /, "at ");
  return `You made one ${last?.ended_at ? sinceThen(last.ended_at) : "a moment ago"}. The next one can begin ${next}.`;
}

/** When the command of the owner last took a backup to another place. The page works without it. */
function useCopied(lastRun: string | null): string | null {
  const [copiedAt, setCopiedAt] = useState<string | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    fetchBackupStatus({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted && status === 200) {
          setCopiedAt(body.off_host?.command_at ?? null);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [lastRun]);
  return copiedAt;
}

/* What the page shows until the server says something about a run itself. */

const notBegun = { running: false, waiting: true, step: "", done: 0, total: 0, started_at: null, ended_at: null, failed: "", need_bytes: 0, free_bytes: 0 };

function newBackup(id: string): BackupRun {
  return { ...notBegun, id, by: "owner", backup_id: "" };
}

/** What was sent of a file: all of it, or as much as came through until the owner stopped it. */
function arrived({ name, size, received }: Sending): BackupFile {
  const state = received >= size ? "opening" : "sending";
  return { id: "", name, size_bytes: size, received_bytes: received, state, done_bytes: 0, failed: "", need_bytes: 0, free_bytes: 0 };
}

const noRestore = {
  ...notBegun,
  way: "",
  database: "",
  kept_id: "",
  backup_id: "",
  backup_at: null,
  can_stop: false,
  detail: "",
  name: "",
  kept_name: "",
  kept_state: "" as const,
  keys: 0,
  new_password: false,
  left_out: [],
  left_count: 0,
  databases: [],
  parts: [],
};

function newRestore(id: string, request: RestoreRequest, from: Backup): RestoreRun {
  const database = request.what === "database" ? request.database : "";
  return { ...noRestore, id, action: "restore", what: request.what, way: request.way, database, backup_id: from.id, backup_at: from.made_at };
}

function newKeptRun(id: string, action: "exchange" | "delete", kept: Kept): RestoreRun {
  return {
    ...noRestore,
    id,
    action,
    what: kept.what,
    database: kept.of,
    kept_id: kept.id,
    kept_name: action === "delete" ? kept.name : "",
    kept_state: kept.state,
  };
}
