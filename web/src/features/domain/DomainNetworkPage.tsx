import { Fragment, FormEvent, useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";
import { WhenStamp } from "../../components/AuditText";
import {
  applyDomain,
  confirmDomainManualAccess,
  confirmDomainReachable,
  disconnectDomain,
  errorMessage,
  fetchDomain,
  fetchDomainHealth,
  issueDomainTLS,
  parseDomainHealth,
  setDomainAccessPolicy,
  setDomainOAuthClient,
  setDomainToken,
  startDomainOAuth,
  verifyDomainManual,
  type DomainActivity,
  type DomainActivityStep,
  type DomainApplyPayload,
  type DomainHealth,
  type DomainStatusPayload,
} from "../../api/domain";
import { loadMessage } from "../../api/client";
import Choice from "../../components/Choice";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog, { DialogError } from "../../components/Dialog";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import NameField from "../../components/NameField";
import PasswordField from "../../components/PasswordField";
import ServiceLead from "../../components/ServiceRow";
import { isPrivateConnection } from "../../connection";
import SettingRow from "../settings/SettingRow";
import { DomainEndpointField, Step, type StepState } from "./DomainParts";
import DomainTroubles from "./DomainTroubles";
import { DOMAIN_ENDPOINTS, type DomainEndpointDef } from "./endpoints";
import {
  certificateLine,
  moment,
  preparedCertificateLine,
  reasonOf,
  recordText,
  tokenWords,
  troublesOf,
  type Trouble,
} from "./health";
import TokenDialog, { maxTokenLength, TokenHelp } from "./TokenDialog";
import { displayText } from "../../text/displayText";
import type { OAuthResult } from "../../components/shell/AppShell";

type DomainNetworkPageProps = {
  csrf: string;
  oauthResult?: OAuthResult | null;
  onSelectArticle?: (id: string) => void;
};

const sessionExpired = "Your session has expired. Sign in again to continue.";
const statusMissing = "it is not known which addresses this server has";
const pollEvery = 1500;
const pollTimeout = 15_000;
// The server asks others for this and gives up after 20 seconds.
const healthTimeout = 30_000;

const accessAppsLink = "https://one.dash.cloudflare.com/?to=/:account/access/apps";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function suggestedConsoleHostname(zone: string): string {
  const z = zone.trim().toLowerCase();
  if (z === "" || z.includes(" ") || !z.includes(".")) {
    return "";
  }
  return `console.${z}`;
}

function suggestedSubHostname(prefix: string, zone: string): string {
  const z = zone.trim().toLowerCase();
  if (z === "" || z.includes(" ") || !z.includes(".")) {
    return "";
  }
  return `${prefix}.${z}`;
}

function isDomainStatus(body: DomainStatusPayload): body is DomainStatusPayload & { configured: boolean } {
  return typeof body.configured === "boolean";
}

const ACTIVITY_TITLES: Record<string, string> = {
  apply: "Adding the domain",
  manual_apply: "Saving the DNS plan",
  access_policy: "Updating Access",
  confirm_access: "Updating Access",
  tls: "Getting the certificate",
  confirm: "Closing the setup address",
  disconnect: "Disconnecting the domain",
  token: "Replacing the token",
};

const ACTIVITY_STATES: Record<string, string> = {
  pending: "Waiting",
  running: "In progress",
  done: "Done",
  failed: "Failed",
};

const ACTIVITY_LABELS: Record<string, string> = {
  discover_zone: "Looking up the zone",
  create_tunnel: "Creating the tunnel",
  write_dns: "Writing DNS records",
  create_access: "Creating Access applications",
  store_connector: "Storing the connector on the server",
  queue_tls: "Queuing certificates",
  save_config: "Saving the domain record",
  write_instructions: "Preparing DNS instructions",
  access_policy: "Adding the Access allow policy",
  confirm_access: "Recording that Access is configured",
  issue_tls: "Asking Let’s Encrypt for db and rs",
  close_bootstrap: "Closing the setup address",
  disconnect: "Removing domain resources",
  try_renewal: "Trying a renewal with the new token",
};

/** What Redgres did with the certificate. What the databases show now is asked apart from this (`certificateLine`). */
function tlsStatusLabel(endpoint: DomainEndpointDef, status: string): string {
  if (status === "failed") return "No certificate, the last try failed";
  if (status === "not_issued") return "No certificate yet";
  if (status === "certificate_prepared" || (endpoint.key === "rs" && status === "issued")) {
    return "Certificate ready, not in use yet";
  }
  return status === "issued" ? "Certificate in use" : "Certificate not known";
}

/** Only a whole moment in UTC. Anything else that a server sends is not shown. */
function safeRetryAfter(value: string | undefined): string | null {
  return value && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(value) ? moment(value) : null;
}

function safeActivityFailure(step: DomainActivityStep): string | null {
  if (step.state !== "failed" || typeof step.failure_code !== "string") {
    return null;
  }
  const code = step.failure_code.replace(/^copy_/, "");
  return reasonOf(code, safeRetryAfter(step.retry_after) ? step.retry_after : undefined);
}

function safeActivityLabel(step: DomainActivityStep): string | null {
  return typeof step.id === "string" ? (ACTIVITY_LABELS[step.id] ?? null) : null;
}

function activityTitle(operation: string | undefined): string {
  if (!operation) {
    return "Domain activity";
  }
  return ACTIVITY_TITLES[operation] ?? "Domain activity";
}

/** Endpoint titles from a 409 that names hostnames already used in Cloudflare. */
function existingEndpoints(fields: Record<string, string> | undefined): string[] {
  return DOMAIN_ENDPOINTS.filter((endpoint) => {
    const field = endpoint.key === "redis" ? "redisinsight" : endpoint.key;
    return fields?.[`hostnames.${field}`] === "exists";
  }).map((endpoint) => endpoint.title);
}

export default function DomainNetworkPage({ csrf, oauthResult = null, onSelectArticle }: DomainNetworkPageProps) {
  const [status, setStatus] = useState<DomainStatusPayload | null>(null);
  const [statusError, setStatusError] = useState("");
  const [loading, setLoading] = useState(true);

  const [health, setHealth] = useState<DomainHealth | null>(null);
  const [healthState, setHealthState] = useState<"asking" | "there" | "silent">("asking");
  const [healthRound, setHealthRound] = useState(0);
  const [tokenDialog, setTokenDialog] = useState(false);
  const [tokenReplaced, setTokenReplaced] = useState<"" | "stored" | "trying">("");

  const [token, setToken] = useState("");
  const [tokenError, setTokenError] = useState("");
  const [tokenBusy, setTokenBusy] = useState(false);
  const [tokenSaved, setTokenSaved] = useState(false);

  const [zone, setZone] = useState("");
  const [hostname, setHostname] = useState("");
  const [dbHostname, setDbHostname] = useState("");
  const [rsHostname, setRsHostname] = useState("");
  const [pgadminHostname, setPgadminHostname] = useState("");
  const [redisInsightHostname, setRedisInsightHostname] = useState("");
  const [originIP, setOriginIP] = useState("");
  const [dnsProvider, setDnsProvider] = useState<"cloudflare" | "manual">("cloudflare");
  // Whoever comes back from Cloudflare without an authorization chose OAuth before, and needs its step again.
  const [authMethod, setAuthMethod] = useState<"api_token" | "oauth">(oauthResult ? "oauth" : "api_token");
  const [manualInstructions, setManualInstructions] = useState<string[]>([]);
  const [manualVerifyBusy, setManualVerifyBusy] = useState(false);
  const [manualVerifyError, setManualVerifyError] = useState("");
  const [manualVerifyResults, setManualVerifyResults] = useState<Record<string, string> | null>(null);
  const [manualAccessBusy, setManualAccessBusy] = useState(false);
  const [manualAccessError, setManualAccessError] = useState("");
  const hostnameEdited = useRef(false);
  const dbEdited = useRef(false);
  const rsEdited = useRef(false);
  const pgadminEdited = useRef(false);
  const redisInsightEdited = useRef(false);
  const [applyError, setApplyError] = useState("");
  const [applyBusy, setApplyBusy] = useState(false);
  const [applyResult, setApplyResult] = useState<DomainApplyPayload | null>(null);
  const [replaceTitles, setReplaceTitles] = useState<string[]>([]);
  const [replaceTyped, setReplaceTyped] = useState("");

  const [disconnectOpen, setDisconnectOpen] = useState(false);
  const [disconnectConfirm, setDisconnectConfirm] = useState("");
  const [disconnectError, setDisconnectError] = useState("");
  const [disconnectBusy, setDisconnectBusy] = useState(false);
  const [tokenCopyLeft, setTokenCopyLeft] = useState(false);

  const [allowEmails, setAllowEmails] = useState<string[]>([""]);
  const [allowError, setAllowError] = useState("");
  const [allowBusy, setAllowBusy] = useState(false);

  const [oauthClientID, setOauthClientID] = useState("");
  const [oauthClientSecret, setOauthClientSecret] = useState("");
  const [oauthPassword, setOauthPassword] = useState("");
  const [oauthError, setOauthError] = useState("");
  const [oauthBusy, setOauthBusy] = useState(false);

  const [tlsError, setTlsError] = useState("");
  const [tlsBusy, setTlsBusy] = useState(false);
  const [cooldownNow, setCooldownNow] = useState(() => Date.now());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [confirmTyped, setConfirmTyped] = useState("");
  const [confirmError, setConfirmError] = useState("");
  const [firewallWarning, setFirewallWarning] = useState(false);
  // The address that this page came from is closed: nothing here gets an answer any more.
  const [closedHere, setClosedHere] = useState(false);
  const [confirmBusy, setConfirmBusy] = useState(false);

  const abortRef = useRef<AbortController | null>(null);
  const pollAbortRef = useRef<AbortController | null>(null);
  const tokenInputRef = useRef<HTMLInputElement | null>(null);
  const disconnectButtonRef = useRef<HTMLButtonElement | null>(null);
  const disconnectReturnRef = useRef<HTMLElement | null>(null);
  const headingRef = useRef<HTMLHeadingElement | null>(null);
  const confirmButtonRef = useRef<HTMLButtonElement | null>(null);
  const applyButtonRef = useRef<HTMLButtonElement | null>(null);
  const tokenOpenerRef = useRef<HTMLElement | null>(null);
  const tokenButtonRef = useRef<HTMLButtonElement | null>(null);

  function clearTokenField() {
    setToken("");
    if (tokenInputRef.current) {
      tokenInputRef.current.value = "";
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    void loadStatus(controller);
    return () => {
      controller.abort();
    };
  }, []);

  useEffect(() => {
    const shouldPoll =
      applyBusy ||
      allowBusy ||
      tlsBusy ||
      confirmBusy ||
      disconnectBusy ||
      status?.activity?.in_progress === true;
    if (!shouldPoll) {
      return;
    }
    const poll = () => {
      // Let a slow answer finish: aborting it on every tick would mean progress
      // never appears when the server takes longer than one interval.
      if (document.hidden || pollAbortRef.current) {
        return;
      }
      const controller = new AbortController();
      pollAbortRef.current = controller;
      const timeout = window.setTimeout(() => controller.abort(), pollTimeout);
      void loadStatus(controller, { quiet: true }).finally(() => {
        window.clearTimeout(timeout);
        if (pollAbortRef.current === controller) {
          pollAbortRef.current = null;
        }
      });
    };
    poll();
    const timer = window.setInterval(poll, pollEvery);
    return () => {
      window.clearInterval(timer);
      pollAbortRef.current?.abort();
      pollAbortRef.current = null;
    };
  }, [applyBusy, allowBusy, tlsBusy, confirmBusy, disconnectBusy, status?.activity?.in_progress]);

  // What is true now is asked apart, because it takes some seconds, and again when something here has ended.
  const askHealth = status?.configured === true && status.activity?.in_progress !== true && !disconnectBusy;
  useEffect(() => {
    if (!askHealth) {
      return;
    }
    const controller = new AbortController();
    const timeout = window.setTimeout(() => {
      controller.abort();
      setHealthState("silent");
    }, healthTimeout);
    setHealthState("asking");
    fetchDomainHealth({ signal: controller.signal })
      .then((result) => {
        const answer = result.status === 200 ? parseDomainHealth(result.body) : null;
        if (!controller.signal.aborted) {
          setHealth(answer);
          setHealthState(answer ? "there" : "silent");
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setHealthState("silent");
        }
      })
      .finally(() => window.clearTimeout(timeout));
    return () => {
      window.clearTimeout(timeout);
      controller.abort();
    };
  }, [askHealth, healthRound]);

  async function loadStatus(controller: AbortController, opts?: { quiet?: boolean }) {
    if (!opts?.quiet) {
      setLoading(true);
      setStatusError("");
    }
    try {
      const result = await fetchDomain({ signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && isDomainStatus(result.body)) {
        setStatus(result.body);
        if (result.body.configured && typeof result.body.zone === "string") {
          setZone(result.body.zone);
        }
        if (result.body.configured && typeof result.body.hostname === "string") {
          setHostname(result.body.hostname);
          hostnameEdited.current = true;
        }
        if (result.body.configured && Array.isArray(result.body.instructions)) {
          setManualInstructions(result.body.instructions);
        }
        return;
      }
      if (opts?.quiet && result.status !== 401) {
        return;
      }
      setStatusError(loadMessage(result, statusMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      if (opts?.quiet) {
        return;
      }
      setStatusError(loadMessage(null, statusMissing));
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }

  function refresh() {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void loadStatus(controller);
    setHealthRound((round) => round + 1);
  }

  function handleZoneChange(value: string) {
    setZone(value);
    if (!hostnameEdited.current) {
      setHostname(suggestedConsoleHostname(value));
    }
    if (!dbEdited.current) {
      setDbHostname(suggestedSubHostname("db", value));
    }
    if (!rsEdited.current) {
      setRsHostname(suggestedSubHostname("rs", value));
    }
    if (!pgadminEdited.current) {
      setPgadminHostname(suggestedSubHostname("pgadmin", value));
    }
    if (!redisInsightEdited.current) {
      setRedisInsightHostname(suggestedSubHostname("redis", value));
    }
  }

  async function handleTokenSubmit(event: FormEvent) {
    event.preventDefault();
    const trimmed = token.trim();
    if (trimmed === "" || trimmed.length > maxTokenLength || /\s/.test(trimmed) || tokenBusy) {
      setTokenError("That is not a token. Copy the whole line that Cloudflare shows after the token is made.");
      return;
    }
    setTokenBusy(true);
    setTokenError("");
    setTokenSaved(false);
    try {
      const result = await setDomainToken(trimmed, csrf);
      clearTokenField();
      if (result.status === 200 && result.body.ok === true) {
        setTokenSaved(true);
        return;
      }
      if (result.status === 401) {
        setTokenError(sessionExpired);
        return;
      }
      setTokenError(errorMessage(result.body, "The token was not stored. Try again in a few minutes."));
    } catch {
      clearTokenField();
      setTokenError("Redgres did not answer, so it is not known whether the token was stored. Enter it again.");
    } finally {
      setTokenBusy(false);
    }
  }

  async function submitApply(replaceExisting: boolean) {
    const z = zone.trim().toLowerCase();
    const consoleHost = hostname.trim().toLowerCase();
    const dbHost = dbHostname.trim().toLowerCase();
    const rsHost = rsHostname.trim().toLowerCase();
    const pgadminHost = pgadminHostname.trim().toLowerCase();
    const redisHost = redisInsightHostname.trim().toLowerCase();
    const origin = originIP.trim();
    if (
      z === "" ||
      consoleHost === "" ||
      dbHost === "" ||
      rsHost === "" ||
      pgadminHost === "" ||
      redisHost === "" ||
      origin === "" ||
      applyBusy
    ) {
      setApplyError("Fill in the zone, every address and the origin IP.");
      return;
    }
    setApplyBusy(true);
    setApplyError("");
    setApplyResult(null);
    try {
      const result = await applyDomain(
        {
          zone: z,
          originIP: origin,
          hostnames: {
            console: consoleHost,
            db: dbHost,
            rs: rsHost,
            pgadmin: pgadminHost,
            redis: redisHost,
          },
          dnsProvider,
          replaceExisting,
        },
        csrf,
      );
      if (result.status === 200 && Array.isArray(result.body.instructions)) {
        setManualInstructions(result.body.instructions);
        setApplyResult(result.body);
        refresh();
        return;
      }
      if (result.status === 200 && typeof result.body.hostname === "string") {
        setApplyResult(result.body);
        refresh();
        return;
      }
      if (result.status === 200 && result.body.hostnames?.console) {
        setApplyResult(result.body);
        refresh();
        return;
      }
      if (result.status === 401) {
        setApplyError(sessionExpired);
        return;
      }
      // A second 409 means the server cannot replace them; its message says why.
      const existing =
        result.status === 409 && !replaceExisting ? existingEndpoints(result.body.error?.fields) : [];
      if (existing.length > 0) {
        setReplaceTitles(existing);
        return;
      }
      setApplyError(errorMessage(result.body, "The domain was not connected. Try again in a few minutes."));
    } catch {
      setApplyError("Redgres did not answer, so it is not known how far it came. Choose Refresh, then go on from there.");
    } finally {
      if (replaceExisting) {
        setReplaceTitles([]);
        setReplaceTyped("");
      }
      setApplyBusy(false);
    }
  }

  function handleApply(event: FormEvent) {
    event.preventDefault();
    if (!applyBusy) {
      void submitApply(false);
    }
  }

  async function handleDisconnect() {
    if (disconnectBusy) {
      return;
    }
    const expected = typeof status?.hostname === "string" ? status.hostname : "";
    if (disconnectConfirm !== expected) {
      setDisconnectError("Type the exact hostname to confirm disconnect.");
      return;
    }
    setDisconnectBusy(true);
    setDisconnectError("");
    try {
      const result = await disconnectDomain(csrf);
      if (result.status === 200 && result.body.ok === true) {
        // The button leaves with the domain, so focus goes to the page.
        disconnectReturnRef.current = headingRef.current;
        setTokenCopyLeft(result.body.root_copy_removed === false);
        setTokenReplaced("");
        setHealth(null);
        setDisconnectOpen(false);
        setDisconnectConfirm("");
        setApplyResult(null);
        setAllowEmails([""]);
        hostnameEdited.current = false;
        dbEdited.current = false;
        rsEdited.current = false;
        pgadminEdited.current = false;
        redisInsightEdited.current = false;
        setZone("");
        setHostname("");
        setDbHostname("");
        setRsHostname("");
        setPgadminHostname("");
        setRedisInsightHostname("");
        setOriginIP("");
        refresh();
        return;
      }
      if (result.status === 401) {
        setDisconnectError(sessionExpired);
        return;
      }
      setDisconnectError(errorMessage(result.body, "The domain is not disconnected yet. Choose Disconnect again."));
      refresh();
    } catch {
      setDisconnectError("Redgres did not answer, so it is not known how far it came. Choose Disconnect again.");
      refresh();
    } finally {
      setDisconnectBusy(false);
    }
  }

  async function handleAccessAllow(event: FormEvent) {
    event.preventDefault();
    const emails = allowEmails.map((e) => e.trim()).filter((e) => e !== "");
    if (emails.length === 0 || allowBusy) {
      setAllowError("Enter at least one e-mail address.");
      return;
    }
    if (emails.length > 8) {
      setAllowError("Eight addresses are the most.");
      return;
    }
    setAllowBusy(true);
    setAllowError("");
    try {
      const result = await setDomainAccessPolicy(emails, csrf);
      setAllowEmails([""]);
      if (result.status === 200 && result.body.ok === true) {
        refresh();
        return;
      }
      if (result.status === 401) {
        setAllowError(sessionExpired);
        return;
      }
      setAllowError(errorMessage(result.body, "Nobody was allowed yet. Try again in a few minutes."));
    } catch {
      setAllowEmails([""]);
      setAllowError("Redgres did not answer, so it is not known who may sign in now. Choose Refresh.");
    } finally {
      setAllowBusy(false);
    }
  }

  async function handleOAuthConnect(event: FormEvent) {
    event.preventDefault();
    const clientID = oauthClientID.trim();
    const clientSecret = oauthClientSecret.trim();
    if (clientID === "" || clientSecret === "" || oauthPassword === "" || oauthBusy) {
      setOauthError("Enter the client ID, the client secret and your Redgres password.");
      return;
    }
    setOauthBusy(true);
    setOauthError("");
    try {
      const storeResult = await setDomainOAuthClient(clientID, clientSecret, oauthPassword, csrf);
      const refused = storeResult.body.error?.code;
      if (refused === "reauth_required" || refused === "rate_limited") {
        // Nothing was stored, and only the password has to be typed again.
        setOauthError(refused === "reauth_required" ? wrongOwnerPassword : errorMessage(storeResult.body, ""));
        return;
      }
      setOauthClientSecret("");
      if (storeResult.status !== 200) {
        setOauthError(errorMessage(storeResult.body, "The OAuth client was not stored. Try again in a few minutes."));
        return;
      }
      const startResult = await startDomainOAuth(oauthPassword, csrf);
      if (startResult.status === 200 && typeof startResult.body.authorize_url === "string") {
        window.location.assign(startResult.body.authorize_url);
        return;
      }
      setOauthError(errorMessage(startResult.body, "The sign-in at Cloudflare could not begin. Try again in a few minutes."));
    } catch {
      setOauthClientSecret("");
      setOauthError("Redgres did not answer. Enter the secret again and try once more.");
    } finally {
      setOauthPassword("");
      setOauthBusy(false);
    }
  }

  async function handleTLSIssue() {
    if (tlsBusy || operationRunning) {
      return;
    }
    setTlsBusy(true);
    setTlsError("");
    try {
      const result = await issueDomainTLS(csrf);
      // 202 means the server keeps working on it; status polling shows the result.
      if ((result.status === 202 || result.status === 200) && result.body.ok === true) {
        refresh();
        return;
      }
      setTlsError(errorMessage(result.body, "The certificate could not be asked for. Try again in a few minutes."));
      refresh();
    } catch {
      setTlsError("Redgres did not answer, so it is not known whether it asks for the certificate. Choose Refresh.");
      refresh();
    } finally {
      setTlsBusy(false);
    }
  }

  async function handleManualVerify() {
    if (manualVerifyBusy) {
      return;
    }
    setManualVerifyBusy(true);
    setManualVerifyError("");
    try {
      const result = await verifyDomainManual(csrf);
      if (result.status === 200 && result.body.results) {
        setManualVerifyResults(result.body.results);
        return;
      }
      setManualVerifyError(errorMessage(result.body, "The records could not be looked up. Try again in a few minutes."));
    } catch {
      setManualVerifyError("Redgres did not answer. Try again in a few minutes.");
    } finally {
      setManualVerifyBusy(false);
    }
  }

  async function handleManualConfirmAccess() {
    if (manualAccessBusy) {
      return;
    }
    setManualAccessBusy(true);
    setManualAccessError("");
    try {
      const result = await confirmDomainManualAccess(csrf);
      if (result.status === 200 && result.body.ok === true) {
        refresh();
        return;
      }
      setManualAccessError(errorMessage(result.body, "That was not saved. Try again in a few minutes."));
    } catch {
      setManualAccessError("Redgres did not answer, so it is not known whether that was saved. Choose Refresh.");
    } finally {
      setManualAccessBusy(false);
    }
  }

  async function handleConfirmReachable() {
    if (confirmBusy) {
      return;
    }
    const expected = status?.hostname ?? "";
    if (confirmTyped !== expected) {
      setConfirmError("Type the exact hostname to close the setup address.");
      return;
    }
    setConfirmBusy(true);
    setConfirmError("");
    try {
      const result = await confirmDomainReachable(csrf);
      if (result.status === 200 && result.body.ok === true) {
        setConfirmOpen(false);
        setConfirmTyped("");
        setFirewallWarning(result.body.bootstrap_ufw_attempted === true && result.body.bootstrap_ufw_removed === false);
        if (result.body.bootstrap_still_open === false && !isPrivateConnection()) {
          setClosedHere(true);
          return;
        }
        refresh();
        return;
      }
      if (result.status === 401) {
        setConfirmError(sessionExpired);
        return;
      }
      setConfirmError(errorMessage(result.body, "The setup address is still open. Try again in a few minutes."));
    } catch {
      setConfirmError("Redgres did not answer, so it is not known whether the setup address has closed. Open the console at its own address.");
    } finally {
      setConfirmBusy(false);
    }
  }

  const configured = status?.configured === true;
  const disconnectPending = status?.disconnect_pending === true;
  const isManual = status?.dns_provider === "manual" || dnsProvider === "manual";
  const showWizard = status?.configured === false && !statusError;
  const showCloudflareTokenWizard = showWizard && dnsProvider === "cloudflare";
  const canApply =
    showWizard &&
    zone.trim() !== "" &&
    hostname.trim() !== "" &&
    dbHostname.trim() !== "" &&
    rsHostname.trim() !== "" &&
    pgadminHostname.trim() !== "" &&
    redisInsightHostname.trim() !== "" &&
    originIP.trim() !== "" &&
    !applyBusy &&
    (dnsProvider === "manual" || authMethod === "api_token");
  const accessAllow = status?.access === "allow";
  const operationRunning = status?.activity?.in_progress === true;
  const bootstrapOpen = status?.bootstrap_still_open === true;
  const consoleAddress = `https://${status?.hostname ?? ""}`;
  // A sign-in there closes the setup address. When it is open all the same, only the button is left.
  const atConsoleAddress = window.location.origin === consoleAddress;
  const resultTunnelID = status?.tunnel_id ?? applyResult?.tunnel_id;
  const credential = status?.credential ?? "none";
  const tlsDb = status?.tls?.db ?? "not_issued";
  const tlsRS = status?.tls?.rs ?? status?.tls?.redis ?? "not_issued";
  const tlsDBReady = tlsDb === "issued" || tlsDb === "certificate_prepared";
  const tlsRSReady = tlsRS === "issued" || tlsRS === "certificate_prepared";
  const problem = health?.certificate?.problem;
  const tlsRetryAfter =
    status?.activity?.steps?.find(
      (step) => step.state === "failed" && step.failure_code === "rate_limited" && safeRetryAfter(step.retry_after),
    )?.retry_after ?? (problem?.code === "rate_limited" ? problem.retry_after : undefined);
  const tlsRetryAt = tlsRetryAfter && safeRetryAfter(tlsRetryAfter) ? Date.parse(tlsRetryAfter) : 0;
  const tlsCooldownActive = tlsRetryAt > cooldownNow;

  useEffect(() => {
    if (!tlsCooldownActive) {
      return;
    }
    const delay = Math.min(Math.max(tlsRetryAt - Date.now() + 25, 25), 2_147_483_647);
    const timer = window.setTimeout(() => setCooldownNow(Date.now()), delay);
    return () => window.clearTimeout(timer);
  }, [cooldownNow, tlsCooldownActive, tlsRetryAt]);

  useEffect(() => {
    if (closedHere) {
      headingRef.current?.focus();
    }
  }, [closedHere]);

  const manualSteps = isManual;
  const oauthPending =
    configured && accessAllow && !isManual && authMethod === "oauth" && credential !== "api_token" && credential !== "oauth";
  const certificatesPending = configured && !isManual && (!tlsDBReady || !tlsRSReady);
  const setupDone = configured && accessAllow && !certificatesPending && !bootstrapOpen && !oauthPending;
  const showSteps = showWizard || (configured && !disconnectPending && !setupDone);
  // The step for the certificates has its own button, and says beside it what the server answered.
  const tlsStepOpen = showSteps && certificatesPending && accessAllow;
  const accessNumber = manualSteps ? 3 : 4;
  const stepState = (current: boolean, done: boolean): StepState => (done ? "done" : current ? "current" : "todo");
  const oauthConfirmed = oauthResult === "connected" && credential === "oauth";
  const oauthUnconfirmed = oauthResult === "failed" || (oauthResult === "connected" && status !== null && !oauthConfirmed);

  // A finished setup needs no log. A running or failed operation always does, unless the status says it below.
  const activitySteps = Array.isArray(status?.activity?.steps) ? status.activity.steps : [];
  const activityFailed = activitySteps.some((step) => step.state === "failed");
  const toldBelow = problem !== undefined && ["tls", "token"].includes(status?.activity?.operation ?? "");
  const showActivity = !setupDone || operationRunning || (activityFailed && !toldBelow);

  const troubles = troublesOf(health, {
    console: status?.hostname ?? "",
    db: status?.hostnames?.db ?? "",
    zone: status?.zone ?? "",
    manual: status?.dns_provider === "manual",
    leaving: disconnectPending,
  });
  const dbCertificate = certificateLine(health);
  const doorOpen = health?.door?.state === "open";
  // Without an answer of now nothing here says more than what Redgres did once.
  const silent = healthState === "silent";
  const doorUnasked = silent || (health !== null && health.door?.state !== "closed");
  const tokenSaid = silent ? tokenWords.unknown : health?.token ? tokenWords[health.token.state] : undefined;

  function openTokenDialog(opener: HTMLElement) {
    tokenOpenerRef.current = opener;
    setTokenReplaced("");
    setTokenDialog(true);
  }

  function actionOf(trouble: Trouble): ReactNode {
    if (trouble.id === "token") {
      return (
        <button type="button" className="text-button" onClick={(event) => openTokenDialog(event.currentTarget)}>
          Replace the token
        </button>
      );
    }
    if (trouble.id === "certificate") {
      return (
        <button
          type="button"
          className="text-button"
          disabled={tlsCooldownActive}
          aria-disabled={tlsBusy || operationRunning || undefined}
          onClick={() => void handleTLSIssue()}
        >
          Get it again
        </button>
      );
    }
    return status?.dns_provider === "manual" ? null : (
      <a className="text-button" href={accessAppsLink} target="_blank" rel="noreferrer">
        Open Access at Cloudflare
        <Icon name="external" size={14} />
      </a>
    );
  }

  const tokenNote =
    tokenReplaced === ""
      ? null
      : tokenReplaced === "stored" || certificatesPending || activityFailed
        ? "Cloudflare accepts the new token, and it is stored on the server."
        : operationRunning || status?.activity?.operation !== "token"
          ? "Cloudflare accepts the new token, and it is stored on the server. Redgres now tries a renewal with it, which can take some minutes."
          : "The new token works. A trial renewal of the certificate went well.";

  const overview = status && !statusError && configured ? (
      <section className="domain-status" aria-labelledby="domain-status-heading">
        <h2 id="domain-status-heading">Status</h2>
        {!askHealth && health === null ? null : (
          <p className="muted-copy domain-checked">
            {askHealth && healthState === "asking" ? (
              <>
                <Icon name="spinner" size={14} className="spinner" />
                Checking the certificate, the address and Cloudflare
              </>
            ) : healthState !== "silent" && health ? (
              <span>
                Checked <WhenStamp value={health.checked_at} brief />
              </span>
            ) : (
              "What is true now could not be checked. Choose Refresh to look once more."
            )}
          </p>
        )}
        {disconnectPending ? (
          <p className="form-error" role="status">
            The domain is not disconnected yet. Choose Disconnect domain again to finish it. Until then nothing else can
            be changed here.
          </p>
        ) : null}
        <DomainTroubles troubles={troubles} actionOf={actionOf} />
        {tlsError && !tlsStepOpen ? (
          <p className="form-error" role="alert">
            {tlsError}
          </p>
        ) : null}
        <ul className="address-list" aria-label="Configured endpoints">
          {DOMAIN_ENDPOINTS.map((endpoint) => {
            const host =
              endpoint.key === "console"
                ? (status.hostname ?? status.hostnames?.console ?? "")
                : (status.hostnames?.[endpoint.key] ?? "");
            const tlsStatus = endpoint.key === "db" ? tlsDb : endpoint.key === "rs" ? tlsRS : undefined;
            const shown =
              endpoint.key === "db" ? dbCertificate : endpoint.key === "rs" && tlsRSReady ? preparedCertificateLine(health) : null;
            const bad = shown ? shown.mark === "bad" : tlsStatus === "failed";
            return (
              <li key={endpoint.key} className="service-row address-row">
                <ServiceLead mark={endpoint.service ?? "redgres"}>
                  <h3>{endpoint.title}</h3>
                  <p className="muted-copy">{endpoint.routing}</p>
                </ServiceLead>
                <div className="address-value">
                  <p className="bidi-isolate identifier">{host ? displayText(host) : "—"}</p>
                  {tlsStatus ? (
                    <p
                      className={
                        bad ? "address-tls address-tls-failed" : shown?.mark ? "address-tls address-tls-warn" : "address-tls"
                      }
                    >
                      {shown?.text ?? tlsStatusLabel(endpoint, tlsStatus)}
                    </p>
                  ) : null}
                </div>
              </li>
            );
          })}
        </ul>
        <dl className="fact-list domain-facts">
          {status.zone ? (
            <div>
              <dt>Zone</dt>
              <dd className="bidi-isolate identifier">{displayText(status.zone)}</dd>
            </div>
          ) : null}
          {status.origin_ip ? (
            <div>
              <dt>Origin IP</dt>
              <dd className="bidi-isolate identifier">{displayText(status.origin_ip)}</dd>
            </div>
          ) : null}
          <div>
            <dt>Cloudflare access</dt>
            <dd className={tokenSaid?.bad ? "address-tls-warn" : undefined}>
              {credential === "oauth" ? "Cloudflare OAuth" : credential === "api_token" ? "API token" : "None"}
              {credential === "none" || !tokenSaid ? null : `, ${tokenSaid.text}`}
            </dd>
          </div>
          <div>
            <dt>Who may sign in</dt>
            <dd className={doorOpen ? "address-tls-failed" : undefined}>
              {doorOpen
                ? "Everybody can reach the sign-in page"
                : accessAllow
                  ? `Only allowed e-mail addresses${doorUnasked ? ", not checked" : ""}`
                  : "Nobody yet"}
            </dd>
          </div>
          <div>
            <dt>Setup address</dt>
            <dd>{bootstrapOpen ? "Open" : "Closed"}</dd>
          </div>
          {status.tunnel_id || resultTunnelID ? (
            <div className="domain-fact-wide">
              <dt>Tunnel ID</dt>
              <dd className="bidi-isolate identifier">{displayText(status.tunnel_id ?? resultTunnelID ?? "")}</dd>
            </div>
          ) : null}
        </dl>
        {status.dns_provider === "manual" ? null : (
          <div className="domain-token">
            <SettingRow
              id="domain-token"
              name="Cloudflare token"
              about={
                credential === "oauth"
                  ? "Redgres uses OAuth at Cloudflare, and renews the certificate with the token you stored first. A new token replaces both."
                  : "Redgres keeps your addresses going and renews the certificate with it. Replace it when it runs out, or when somebody else may have seen it."
              }
              wide
            >
              <button
                ref={tokenButtonRef}
                type="button"
                className="text-button"
                aria-disabled={operationRunning || undefined}
                onClick={(event) => {
                  if (!operationRunning) {
                    openTokenDialog(event.currentTarget);
                  }
                }}
              >
                Replace the token
              </button>
            </SettingRow>
          </div>
        )}
      </section>
    ) : null;

  const activityPanel = status && !statusError ? (
      <DomainActivityPanel
        activity={status.activity}
        fallbackBusy={applyBusy || allowBusy || tlsBusy || confirmBusy}
      />
    ) : null;

  const steps = showSteps ? (
      <div className="steps">
        <Step
          number={1}
          title="Choose who manages your DNS"
          state={stepState(showWizard, configured)}
          summary={configured ? (isManual ? "You add the records yourself" : "Cloudflare") : undefined}
        >
          {showWizard ? (
            <fieldset className="choice-list">
              <legend className="visually-hidden">DNS provider</legend>
              <Choice
                name="dns_provider"
                value="cloudflare"
                title="Cloudflare"
                about="Redgres creates the tunnel, the DNS records and the sign-in rules for you."
                checked={dnsProvider === "cloudflare"}
                onChange={() => setDnsProvider("cloudflare")}
              />
              <Choice
                name="dns_provider"
                value="manual"
                title="Manual DNS"
                about="Redgres lists the records. You add them at your provider."
                checked={dnsProvider === "manual"}
                onChange={() => setDnsProvider("manual")}
              />
            </fieldset>
          ) : null}
        </Step>

        {manualSteps ? null : (
          <Step
            number={2}
            title="Connect Cloudflare"
            state={stepState(showWizard && !tokenSaved, configured || tokenSaved)}
            summary={
              configured && credential === "api_token"
                ? "API token stored on the server"
                : configured && credential === "oauth"
                  ? "Connected with OAuth"
                  : undefined
            }
          >
            {showCloudflareTokenWizard ? (
              <>
                <fieldset className="choice-list">
                  <legend className="visually-hidden">Cloudflare authorization</legend>
                  <Choice
                    name="cloudflare_auth"
                    value="api_token"
                    title="Paste an API token"
                    about="Once. Redgres also uses it to renew certificates."
                    checked={authMethod === "api_token"}
                    onChange={() => setAuthMethod("api_token")}
                  />
                  <Choice
                    name="cloudflare_auth"
                    value="oauth"
                    title="Use OAuth"
                    about="Only after the console has its own address."
                    checked={authMethod === "oauth"}
                    onChange={() => setAuthMethod("oauth")}
                  />
                </fieldset>
                {authMethod === "oauth" ? (
                  <p className="muted-copy">
                    OAuth cannot add the domain from this setup address. Use an API token to apply; you can switch to
                    OAuth on the console&apos;s own address later.
                  </p>
                ) : (
                  <>
                    <p className="muted-copy">
                      Two things come first at Cloudflare, both without charge: your domain uses its name servers, and your
                      account has a Zero Trust team name.
                      {onSelectArticle ? (
                        <>
                          {" "}
                          <button type="button" className="doc-link" onClick={() => onSelectArticle("connect-domain")}>
                            Connect a domain
                          </button>{" "}
                          shows how.
                        </>
                      ) : null}
                    </p>
                    <TokenHelp />
                    <form className="inline-form" onSubmit={handleTokenSubmit} autoComplete="off">
                      <div className="field-stack">
                        <label htmlFor="domain-cloudflare-token">API token</label>
                        <input
                          ref={tokenInputRef}
                          id="domain-cloudflare-token"
                          name="cloudflare_api_token"
                          type="password"
                          autoComplete="off"
                          value={token}
                          maxLength={maxTokenLength}
                          readOnly={tokenBusy}
                          onChange={(event) => {
                            setToken(event.target.value);
                            setTokenSaved(false);
                            setTokenError("");
                          }}
                          aria-invalid={tokenError ? true : undefined}
                        />
                      </div>
                      <button type="submit" className="text-button" disabled={tokenBusy || token.trim() === ""}>
                        Store token
                      </button>
                    </form>
                    {tokenError ? (
                      <p className="form-error" role="alert">
                        {tokenError}
                      </p>
                    ) : null}
                    {tokenSaved ? (
                      <p className="success-note" role="status">
                        <Icon name="ok" />
                        Cloudflare accepts the token. It is stored on the server and not shown again.
                      </p>
                    ) : null}
                  </>
                )}
              </>
            ) : null}
          </Step>
        )}

        <Step
          number={manualSteps ? 2 : 3}
          title="Name the addresses"
          state={stepState(showWizard && (manualSteps || tokenSaved), configured)}
          summary={configured && status?.hostname ? displayText(status.hostname) : undefined}
        >
          {showWizard ? (
            <form className="address-form" onSubmit={handleApply} autoComplete="off">
              <div className="field-pair">
                <div className="field-stack">
                  <label htmlFor="domain-zone">Zone</label>
                  <input
                    id="domain-zone"
                    name="zone"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    autoCorrect="off"
                    value={zone}
                    readOnly={applyBusy}
                    onChange={(event) => handleZoneChange(event.target.value)}
                    aria-describedby="domain-zone-hint"
                  />
                  <p id="domain-zone-hint" className="muted-copy">
                    Your domain as your DNS provider lists it, for example example.com.
                  </p>
                </div>
                <div className="field-stack">
                  <label htmlFor="domain-origin-ip">Origin IP</label>
                  <input
                    id="domain-origin-ip"
                    name="origin_ip"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    autoCorrect="off"
                    value={originIP}
                    readOnly={applyBusy}
                    onChange={(event) => setOriginIP(event.target.value)}
                    aria-describedby="domain-origin-hint"
                  />
                  <p id="domain-origin-hint" className="muted-copy">
                    The public IP of this server, for example 203.0.113.10. The db and rs addresses point to it
                    directly.
                  </p>
                </div>
              </div>
              <ul className="address-fields" aria-label="Endpoint hostnames">
                {DOMAIN_ENDPOINTS.map((endpoint) => (
                  <DomainEndpointField
                    key={endpoint.key}
                    endpoint={endpoint}
                    value={
                      endpoint.key === "console"
                        ? hostname
                        : endpoint.key === "db"
                          ? dbHostname
                          : endpoint.key === "rs"
                            ? rsHostname
                            : endpoint.key === "pgadmin"
                              ? pgadminHostname
                              : redisInsightHostname
                    }
                    readOnly={applyBusy}
                    onChange={(value) => {
                      if (endpoint.key === "console") {
                        hostnameEdited.current = true;
                        setHostname(value);
                      } else if (endpoint.key === "db") {
                        dbEdited.current = true;
                        setDbHostname(value);
                      } else if (endpoint.key === "rs") {
                        rsEdited.current = true;
                        setRsHostname(value);
                      } else if (endpoint.key === "pgadmin") {
                        pgadminEdited.current = true;
                        setPgadminHostname(value);
                      } else {
                        redisInsightEdited.current = true;
                        setRedisInsightHostname(value);
                      }
                    }}
                  />
                ))}
              </ul>
              {applyError ? (
                <p className="form-error" role="alert">
                  {applyError}
                </p>
              ) : null}
              <div className="step-actions">
                <button
                  ref={applyButtonRef}
                  type="submit"
                  className="primary-button"
                  disabled={!canApply && !applyBusy}
                  aria-disabled={applyBusy || undefined}
                >
                  {dnsProvider === "manual" ? "Save manual plan" : "Apply domain"}
                </button>
                <p className="muted-copy">
                  {dnsProvider === "manual"
                    ? "Nothing is changed at your DNS provider."
                    : tokenSaved || authMethod === "oauth"
                      ? "Existing records with these names are never replaced without asking."
                      : "Needs a stored API token. Existing records with these names are never replaced without asking."}
                </p>
              </div>
            </form>
          ) : null}
        </Step>

        <Step
          number={accessNumber}
          title={manualSteps ? "Add the records and protect the console" : "Say who may sign in"}
          state={stepState(configured, configured && accessAllow && !doorOpen)}
          summary={doorOpen ? "Everybody can reach the sign-in page" : accessAllow ? "Only allowed e-mail addresses" : undefined}
        >
          {configured && !accessAllow && isManual ? (
            <>
              <p className="muted-copy">Do these steps outside Redgres, then confirm.</p>
              {manualInstructions.length > 0 ? (
                <ol className="domain-instructions">
                  {manualInstructions.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ol>
              ) : null}
              {manualVerifyError ? (
                <p className="form-error" role="alert">
                  {manualVerifyError}
                </p>
              ) : null}
              {manualVerifyResults ? (
                <ul className="domain-verify-results">
                  {Object.entries(manualVerifyResults).map(([host, result]) => (
                    <li key={host}>
                      <span className="bidi-isolate identifier">{displayText(host)}</span>{" "}
                      {recordText(result, status?.origin_ip ?? "")}
                    </li>
                  ))}
                </ul>
              ) : null}
              <div className="form-actions">
                <button
                  type="button"
                  className="primary-button"
                  disabled={manualAccessBusy}
                  onClick={() => void handleManualConfirmAccess()}
                >
                  Access configured manually
                </button>
                <button
                  type="button"
                  className="text-button"
                  disabled={manualVerifyBusy}
                  onClick={() => void handleManualVerify()}
                >
                  Verify public DNS
                </button>
              </div>
              {manualAccessError ? (
                <p className="form-error" role="alert">
                  {manualAccessError}
                </p>
              ) : null}
            </>
          ) : null}
          {configured && !accessAllow && !isManual ? (
            <form className="step-form" onSubmit={handleAccessAllow} autoComplete="off">
              <p className="muted-copy">
                Cloudflare sends a code to these addresses before anyone reaches the console, pgAdmin or Redis
                Insight. The server already runs the tunnel connector; do not install cloudflared on this computer.
              </p>
              <div className="field-stack">
                {allowEmails.map((email, index) => (
                  <Fragment key={`access-email-${index}`}>
                    <label htmlFor={`domain-access-email-${index}`}>Allowed e-mail address {index + 1}</label>
                    <input
                      id={`domain-access-email-${index}`}
                      name={`access_email_${index}`}
                      type="email"
                      autoComplete="off"
                      value={email}
                      readOnly={allowBusy}
                      onChange={(event) => {
                        const next = [...allowEmails];
                        next[index] = event.target.value;
                        setAllowEmails(next);
                        setAllowError("");
                      }}
                    />
                  </Fragment>
                ))}
              </div>
              {allowError ? (
                <p className="form-error" role="alert">
                  {allowError}
                </p>
              ) : null}
              <div className="form-actions">
                <button
                  type="submit"
                  className="primary-button"
                  disabled={allowBusy || allowEmails.every((e) => e.trim() === "")}
                >
                  Allow these people
                </button>
                {allowEmails.length < 8 ? (
                  <button
                    type="button"
                    className="text-button"
                    disabled={allowBusy}
                    onClick={() => setAllowEmails([...allowEmails, ""])}
                  >
                    Add another e-mail address
                  </button>
                ) : null}
              </div>
            </form>
          ) : null}
        </Step>

        {oauthPending ? (
          <Step number={5} title="Connect Cloudflare OAuth" state="current">
            <form className="step-form" onSubmit={handleOAuthConnect} autoComplete="off">
              <p className="muted-copy">
                Create a self-hosted OAuth app in Cloudflare with this redirect address, then paste its ID and secret:{" "}
                <span className="bidi-isolate identifier">
                  https://{displayText(status?.hostname ?? "console.example.com")}/api/v1/domain/oauth/callback
                </span>
              </p>
              <div className="field-stack">
                <label htmlFor="domain-oauth-client-id">OAuth client ID</label>
                <input
                  id="domain-oauth-client-id"
                  name="oauth_client_id"
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  autoCorrect="off"
                  value={oauthClientID}
                  readOnly={oauthBusy}
                  onChange={(event) => {
                    setOauthClientID(event.target.value);
                    setOauthError("");
                  }}
                />
                <label htmlFor="domain-oauth-client-secret">OAuth client secret</label>
                <input
                  id="domain-oauth-client-secret"
                  name="oauth_client_secret"
                  type="password"
                  autoComplete="off"
                  value={oauthClientSecret}
                  readOnly={oauthBusy}
                  onChange={(event) => {
                    setOauthClientSecret(event.target.value);
                    setOauthError("");
                  }}
                />
              </div>
              <DialogError value={{ id: "domain-oauth-error", text: oauthError }}>
                <PasswordField
                  value={oauthPassword}
                  submitting={oauthBusy}
                  onChange={(value) => {
                    setOauthPassword(value);
                    setOauthError("");
                  }}
                />
              </DialogError>
              {oauthError ? (
                <p id="domain-oauth-error" className="form-error" role="alert">
                  {oauthError}
                </p>
              ) : null}
              <div className="form-actions">
                <button
                  type="submit"
                  className="primary-button"
                  disabled={oauthBusy || oauthClientID.trim() === "" || oauthClientSecret.trim() === "" || oauthPassword === ""}
                >
                  Connect Cloudflare
                </button>
              </div>
            </form>
          </Step>
        ) : null}

        {manualSteps ? null : (
          <Step
            number={oauthPending ? 6 : 5}
            title="Get the certificates"
            state={stepState(certificatesPending && accessAllow, configured && !certificatesPending)}
            summary={configured && !certificatesPending ? "Issued by Let's Encrypt" : undefined}
          >
            {tlsStepOpen ? (
              <>
                <p className="muted-copy">
                  Free, from Let&apos;s Encrypt, and renewed on their own. This can take a few minutes; you can leave
                  the page.
                </p>
                {tlsError ? (
                  <p className="form-error" role="alert">
                    {tlsError}
                  </p>
                ) : null}
                <div className="form-actions">
                  <button
                    type="button"
                    className="primary-button"
                    disabled={tlsCooldownActive}
                    aria-disabled={tlsBusy || operationRunning || undefined}
                    onClick={() => void handleTLSIssue()}
                  >
                    Issue TLS certificates
                  </button>
                </div>
                {tlsCooldownActive ? (
                  <p className="muted-copy">You can ask again after {moment(tlsRetryAfter)}.</p>
                ) : null}
              </>
            ) : null}
          </Step>
        )}

        <Step
          number={manualSteps ? 4 : oauthPending ? 7 : 6}
          title="Close the setup address"
          state={stepState(configured && accessAllow && bootstrapOpen, configured && !bootstrapOpen)}
          summary={configured && !bootstrapOpen ? "Closed" : undefined}
        >
          {configured && accessAllow && bootstrapOpen ? (
            <>
              <p className="muted-copy">
                {atConsoleAddress ? (
                  "You use the console at its own address, but the setup address on port 8989 is still open. You do not need it any more."
                ) : (
                  <>
                    Open{" "}
                    <a className="bidi-isolate identifier" href={consoleAddress} target="_blank" rel="noreferrer">
                      {displayText(consoleAddress)}
                    </a>{" "}
                    and sign in there. The setup address on port 8989 then closes by itself
                    {isManual ? ", if a Cloudflare tunnel leads to the console" : ""}.{" "}
                    {isPrivateConnection()
                      ? "Go on in the new tab, because this page signs you out."
                      : "Go on in the new tab, because this one stops working, and change your password there: here it was not encrypted."}
                  </>
                )}
              </p>
              {confirmError && !confirmOpen ? (
                <p className="form-error" role="alert">
                  {confirmError}
                </p>
              ) : null}
              <p className="muted-copy">
                {atConsoleAddress ? null : "You can also close it by hand. "}
                <button
                  ref={confirmButtonRef}
                  type="button"
                  className={!atConsoleAddress ? "doc-link" : certificatesPending ? "text-button" : "primary-button"}
                  disabled={confirmBusy}
                  onClick={() => {
                    setConfirmTyped("");
                    setConfirmError("");
                    setConfirmOpen(true);
                  }}
                >
                  Close it now
                </button>
              </p>
            </>
          ) : null}
        </Step>
      </div>
    ) : null;

  return (
    <article className="domain-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1 ref={headingRef} tabIndex={-1}>
              Domain & Network
            </h1>
            <p>
              {configured || status === null
                ? "The addresses of this server, who may open them, and their certificates."
                : "Give this console and your databases their own addresses. With Cloudflare you paste one token and Redgres does the rest."}
            </p>
          </div>
          {closedHere ? null : (
            <button type="button" className="text-button" onClick={refresh}>
              <Icon name="refresh" size={16} />
              Refresh
            </button>
          )}
        </div>
      </header>

      {closedHere ? (
        <p className="success-note" role="status">
          <Icon name="ok" />
          <span>
            The setup address is closed for good. This page was open on it and no longer works. Go on at{" "}
            <a className="bidi-isolate identifier" href={consoleAddress}>
              {displayText(consoleAddress)}
            </a>{" "}
            and change your password there: here it was not encrypted.
          </span>
        </p>
      ) : null}
      {oauthConfirmed && !closedHere ? (
        <p className="success-note" role="status">
          <Icon name="ok" />
          Cloudflare OAuth is connected.
        </p>
      ) : null}
      {oauthUnconfirmed ? (
        <p className="form-warning" role="alert">
          Cloudflare OAuth did not finish. The previous authorization is unchanged. Start the connection again, and sign
          in at Cloudflare with the account that has this domain.
        </p>
      ) : null}
      {firewallWarning ? (
        <p className="form-warning" role="alert">
          The setup address is closed, but its firewall rule could not be removed. Remove it on the server with{" "}
          <code>/usr/libexec/redgres/bootstrap-ufw-remove.sh</code>.
        </p>
      ) : null}
      {tokenCopyLeft ? (
        <p className="form-warning" role="alert">
          The domain is disconnected, but a copy of its Cloudflare token may still be on the server. Revoke the token at
          Cloudflare, or delete the file that <code>journalctl --namespace=+redgres -u redgres</code> names.
        </p>
      ) : null}
      {statusError && !closedHere ? <LoadProblem text={statusError} onRetry={refresh} /> : null}
      {tokenNote && configured && !closedHere ? (
        <p className="success-note" role="status">
          <Icon name="ok" />
          {tokenNote}
        </p>
      ) : null}
      {applyResult && !closedHere ? (
        <p className="success-note" role="status">
          <Icon name="ok" />
          <span>
            <span className="bidi-isolate identifier">{displayText(applyResult.zone ?? "")}</span>{" "}
            {applyResult.dns_provider === "manual"
              ? "is saved. Add the records below at your DNS provider."
              : "is connected. Continue with the next step."}
          </span>
        </p>
      ) : null}

      {loading && status === null && !statusError ? (
        <>
          <p className="visually-hidden" aria-live="polite">
            Loading domain status.
          </p>
          <div className="domain-placeholder" aria-hidden="true">
            <span className="loading-line" />
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
        </>
      ) : null}

      {setupDone || closedHere ? null : steps}
      {showActivity && !closedHere ? activityPanel : null}
      {closedHere ? null : overview}

      {status && !statusError && !closedHere && configured ? (
        <div className="danger-zone">
          <div className="danger-zone-row">
            <div>
              <h3>Remove this domain</h3>
              <p>Deletes the tunnel, DNS records and Access apps Redgres created. These addresses stop working.</p>
            </div>
            <button
              ref={disconnectButtonRef}
              type="button"
              className="danger-button"
              onClick={() => {
                setDisconnectConfirm("");
                setDisconnectError("");
                disconnectReturnRef.current = disconnectButtonRef.current;
                setDisconnectOpen(true);
              }}
            >
              Disconnect domain
            </button>
          </div>
        </div>
      ) : null}

      {replaceTitles.length > 0 && showWizard ? (
        <HostnameConfirmDialog
          title="Replace existing Cloudflare entries?"
          description={
            <>
              Cloudflare already has DNS records or Access apps that Redgres did not create for these hostnames:{" "}
              {replaceTitles.join(", ")}. Continuing deletes and replaces them, and whatever uses them now stops
              working. Nothing has changed yet. Type the exact console hostname to replace them.
            </>
          }
          hostname={hostname.trim().toLowerCase()}
          confirmation={replaceTyped}
          error=""
          submitting={applyBusy}
          submitLabel="Replace and apply"
          restoreFocusRef={applyButtonRef}
          onConfirmationChange={setReplaceTyped}
          onCancel={() => {
            setReplaceTitles([]);
            setReplaceTyped("");
          }}
          onConfirm={() => void submitApply(true)}
        />
      ) : null}

      {tokenDialog && configured ? (
        <TokenDialog
          csrf={csrf}
          zone={status?.zone ?? ""}
          returnFocusRef={tokenOpenerRef}
          onReplaced={(trying) => {
            // The message that asked for a new token leaves with its button.
            tokenOpenerRef.current = tokenButtonRef.current;
            setTokenReplaced(trying ? "trying" : "stored");
            setTokenDialog(false);
            refresh();
          }}
          onCancel={() => setTokenDialog(false)}
        />
      ) : null}

      {disconnectOpen && configured && status?.hostname ? (
        <HostnameConfirmDialog
          title="Disconnect this domain?"
          description={
            <>
              Deletes the tunnel, DNS records and Access apps Redgres created. Other records in your zone stay. To open
              the console afterwards, run this on your own computer, then go to <code>http://127.0.0.1:8790</code>. Use
              your own port if you changed 8790.
              <code className="command-line">ssh -L 8790:127.0.0.1:8790 root@your-server</code>
              Type <span className="bidi-isolate identifier">{displayText(status.hostname)}</span> to confirm.
            </>
          }
          hostname={status.hostname}
          confirmation={disconnectConfirm}
          error={disconnectError}
          submitting={disconnectBusy}
          submitLabel="Disconnect"
          restoreFocusRef={disconnectReturnRef}
          onConfirmationChange={setDisconnectConfirm}
          onCancel={() => {
            setDisconnectOpen(false);
            setDisconnectConfirm("");
            setDisconnectError("");
          }}
          onConfirm={() => void handleDisconnect()}
        />
      ) : null}

      {confirmOpen && configured && status?.hostname ? (
        <HostnameConfirmDialog
          title="Close the setup address?"
          description={
            <>
              Do this only if you can sign in at{" "}
              <span className="bidi-isolate identifier">https://{displayText(status.hostname)}</span>. The setup
              address closes for good. Type the hostname to confirm.
            </>
          }
          hostname={status.hostname}
          confirmation={confirmTyped}
          error={confirmError}
          submitting={confirmBusy}
          submitLabel="Close address"
          restoreFocusRef={confirmButtonRef}
          onConfirmationChange={setConfirmTyped}
          onCancel={() => {
            setConfirmOpen(false);
            setConfirmTyped("");
            setConfirmError("");
          }}
          onConfirm={() => void handleConfirmReachable()}
        />
      ) : null}
    </article>
  );
}

function DomainActivityPanel({
  activity,
  fallbackBusy,
}: {
  activity?: DomainActivity;
  fallbackBusy?: boolean;
}) {
  const steps = Array.isArray(activity?.steps) ? activity.steps : [];
  const visible = steps
    .map((step) => {
      const label = safeActivityLabel(step);
      const state = typeof step.state === "string" ? ACTIVITY_STATES[step.state] : undefined;
      if (!label || !state) {
        return null;
      }
      return {
        key: typeof step.id === "string" && step.id !== "" ? step.id : label,
        label,
        state,
        failure: safeActivityFailure(step),
        raw: step,
      };
    })
    .filter(
      (row): row is { key: string; label: string; state: string; failure: string | null; raw: DomainActivityStep } =>
        row !== null,
    );

  if (visible.length === 0 && !fallbackBusy) {
    return null;
  }

  return (
    <section className="domain-activity" aria-live="polite">
      <h2>{activityTitle(activity?.operation)}</h2>
      {visible.length === 0 ? (
        <p className="muted-copy">Waiting for the server to report the next step.</p>
      ) : (
        <ol className="domain-activity-list">
          {visible.map((row) => (
            <li key={row.key} className={`domain-activity-item is-${row.raw.state ?? "pending"}`}>
              <span className="domain-activity-copy">
                <span className="bidi-isolate">{displayText(row.label)}</span>
                {row.failure ? <span className="domain-activity-detail">{row.failure}</span> : null}
              </span>
              <span className="domain-activity-state">
                {row.raw.state === "running" ? <Icon name="spinner" size={14} className="spinner" /> : null}
                {row.state}
              </span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

function HostnameConfirmDialog({
  title,
  description,
  hostname,
  confirmation,
  error,
  submitting,
  submitLabel,
  restoreFocusRef,
  onConfirmationChange,
  onCancel,
  onConfirm,
}: {
  title: string;
  description: ReactNode;
  hostname: string;
  confirmation: string;
  error: string;
  submitting: boolean;
  submitLabel: string;
  restoreFocusRef: RefObject<HTMLElement | null>;
  onConfirmationChange: (value: string) => void;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const errorId = useId();
  return (
    <Dialog
      title={title}
      intro={description}
      confirmLabel={submitLabel}
      danger
      incomplete={confirmation !== hostname}
      submitting={submitting}
      error={error}
      errorId={errorId}
      returnFocusRef={restoreFocusRef}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      <div className="field-stack">
        <NameField
          label="Confirm hostname"
          name="hostname_confirmation"
          value={confirmation}
          readOnly={submitting}
          invalid={error !== ""}
          describedBy={error ? errorId : undefined}
          onChange={onConfirmationChange}
        />
      </div>
    </Dialog>
  );
}
