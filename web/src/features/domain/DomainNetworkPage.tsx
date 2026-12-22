import { FormEvent, useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";
import {
  applyDomain,
  confirmDomainManualAccess,
  confirmDomainReachable,
  disconnectDomain,
  errorMessage,
  fetchDomain,
  issueDomainTLS,
  setDomainAccessPolicy,
  setDomainOAuthClient,
  setDomainToken,
  startDomainOAuth,
  verifyDomainManual,
  type DomainActivity,
  type DomainActivityStep,
  type DomainApplyPayload,
  type DomainStatusPayload,
} from "../../api/domain";
import { displayText } from "../../text/displayText";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import type { OAuthResult } from "../../components/shell/AppShell";

type DomainNetworkPageProps = {
  csrf: string;
  oauthResult?: OAuthResult | null;
};

const sessionExpired = "Your session has expired. Sign in again to continue.";
const domainUnavailable = "Domain status is unavailable. Try again.";
const maxTokenLength = 512;
const pollEvery = 1500;
const pollTimeout = 15_000;

/** Dashboard permission labels for the per-zone token (OPS-009 token-first apply). */
export const CLOUDFLARE_TOKEN_PERMISSIONS = [
  "Account · Cloudflare Tunnel · Edit",
  "Account · Access: Apps and Policies · Edit",
  "Zone · Zone · Read",
  "Zone · DNS · Edit",
] as const;

export const CLOUDFLARE_DASHBOARD_LINKS = {
  createToken: "https://dash.cloudflare.com/profile/api-tokens",
  accessApps: "https://one.dash.cloudflare.com/?to=/:account/access/apps",
  tunnels: "https://one.dash.cloudflare.com/?to=/:account/cfd_tunnel",
} as const;

export type DomainEndpointKey = "console" | "db" | "rs" | "pgadmin" | "redis";

type DomainEndpointDef = {
  key: DomainEndpointKey;
  title: string;
  description: string;
  routing: string;
  rail?: "postgres" | "redis" | "console";
  placeholder: string;
};

export const DOMAIN_ENDPOINTS: DomainEndpointDef[] = [
  {
    key: "console",
    title: "Redgres console",
    description: "Main control-plane UI.",
    routing: "Cloudflare Tunnel + Access",
    rail: "console",
    placeholder: "console.example.com",
  },
  {
    key: "db",
    title: "PostgreSQL access",
    description: "Direct (5432) and pooled PgBouncer (6432) client connections.",
    routing: "DNS-only (grey cloud) + Let's Encrypt TLS",
    rail: "postgres",
    placeholder: "db.example.com",
  },
  {
    key: "rs",
    title: "Redis connection",
    description: "Loopback Redis on 6380 today (plaintext). Public TLS is not enabled in this release.",
    routing: "DNS-only (grey cloud); Let's Encrypt copy is prepared, Redis TLS not applied",
    rail: "redis",
    placeholder: "rs.example.com",
  },
  {
    key: "pgadmin",
    title: "pgAdmin UI",
    description: "PostgreSQL web console served on loopback.",
    routing: "Cloudflare Tunnel + Access",
    rail: "postgres",
    placeholder: "pgadmin.example.com",
  },
  {
    key: "redis",
    title: "Redis Insight UI",
    description: "Redis web console served on loopback.",
    routing: "Cloudflare Tunnel + Access",
    rail: "redis",
    placeholder: "redis.example.com",
  },
];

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
  tls: "Issuing certificates",
  confirm: "Closing bootstrap",
  disconnect: "Disconnecting the domain",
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
  issue_tls: "Issuing certificates",
  close_bootstrap: "Closing the bootstrap listener",
  disconnect: "Removing domain resources",
};

const TLS_FAILURE_MESSAGES: Record<string, string> = {
  rate_limited: "Let’s Encrypt temporarily rate-limited certificate requests.",
  busy: "Another certificate operation is already running. Wait a moment, then retry.",
  dns: "The DNS challenge did not become ready. Check the DNS-only records, then retry.",
  credentials: "Cloudflare rejected the DNS credentials. Replace the API token before retrying.",
  dependency: "The certificate service did not complete the request. Check the server journal before retrying.",
};

function tlsStatusLabel(endpoint: DomainEndpointDef, status: string): string {
  if (status === "failed") return "Failed";
  if (status === "not_issued") return "Not issued";
  if (endpoint.key === "rs") {
    return status === "issued" || status === "certificate_prepared"
      ? "Certificate prepared; Redis TLS not applied"
      : "Unknown";
  }
  if (endpoint.key === "db") {
    return status === "issued"
      ? "Issued and applied"
      : status === "certificate_prepared"
        ? "Certificate prepared; PostgreSQL TLS not applied"
        : "Unknown";
  }
  return "Unknown";
}

function safeRetryAfter(value: string | undefined): string | null {
  if (!value || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(value)) {
    return null;
  }
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) {
    return null;
  }
  return new Intl.DateTimeFormat("en-GB", {
    day: "2-digit",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
    timeZone: "UTC",
    timeZoneName: "short",
  }).format(date);
}

function safeActivityFailure(step: DomainActivityStep): string | null {
  if (step.state !== "failed" || typeof step.failure_code !== "string") {
    return null;
  }
  const message = TLS_FAILURE_MESSAGES[step.failure_code];
  if (!message) {
    return null;
  }
  const retryAfter = step.failure_code === "rate_limited" ? safeRetryAfter(step.retry_after) : null;
  return retryAfter ? `${message} Retry after ${retryAfter}.` : message;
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

export default function DomainNetworkPage({ csrf, oauthResult = null }: DomainNetworkPageProps) {
  const [status, setStatus] = useState<DomainStatusPayload | null>(null);
  const [statusError, setStatusError] = useState("");
  const [loading, setLoading] = useState(true);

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
  const [authMethod, setAuthMethod] = useState<"api_token" | "oauth">("api_token");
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

  const [allowEmails, setAllowEmails] = useState<string[]>([""]);
  const [allowError, setAllowError] = useState("");
  const [allowBusy, setAllowBusy] = useState(false);

  const [oauthClientID, setOauthClientID] = useState("");
  const [oauthClientSecret, setOauthClientSecret] = useState("");
  const [oauthError, setOauthError] = useState("");
  const [oauthBusy, setOauthBusy] = useState(false);

  const [tlsError, setTlsError] = useState("");
  const [tlsBusy, setTlsBusy] = useState(false);
  const [cooldownNow, setCooldownNow] = useState(() => Date.now());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [confirmTyped, setConfirmTyped] = useState("");
  const [confirmError, setConfirmError] = useState("");
  const [confirmBusy, setConfirmBusy] = useState(false);

  const abortRef = useRef<AbortController | null>(null);
  const pollAbortRef = useRef<AbortController | null>(null);
  const tokenInputRef = useRef<HTMLInputElement | null>(null);
  const disconnectButtonRef = useRef<HTMLButtonElement | null>(null);
  const confirmButtonRef = useRef<HTMLButtonElement | null>(null);
  const applyButtonRef = useRef<HTMLButtonElement | null>(null);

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
      if (result.status === 401) {
        setStatusError(sessionExpired);
        return;
      }
      if (opts?.quiet) {
        return;
      }
      if (result.status === 403) {
        setStatusError(errorMessage(result.body, "You do not have permission to manage domain settings."));
        return;
      }
      setStatusError(errorMessage(result.body, domainUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      if (opts?.quiet) {
        return;
      }
      setStatusError(domainUnavailable);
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
      setTokenError("Enter a single Cloudflare API token (no spaces, max 512 characters).");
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
      setTokenError(errorMessage(result.body, "Cloudflare token could not be stored."));
    } catch {
      clearTokenField();
      setTokenError("Cloudflare token could not be stored.");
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
      setApplyError("Enter zone, all endpoint hostnames, and origin IP.");
      return;
    }
    setApplyBusy(true);
    setApplyError("");
    setApplyResult(null);
    setReplaceTitles([]);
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
      setApplyError(errorMessage(result.body, "Domain apply failed."));
    } catch {
      setApplyError("Domain apply failed.");
    } finally {
      setApplyBusy(false);
    }
  }

  function handleApply(event: FormEvent) {
    event.preventDefault();
    void submitApply(false);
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
      setDisconnectError(errorMessage(result.body, "Disconnect failed."));
      refresh();
    } catch {
      setDisconnectError("Disconnect failed.");
      refresh();
    } finally {
      setDisconnectBusy(false);
    }
  }

  async function handleAccessAllow(event: FormEvent) {
    event.preventDefault();
    const emails = allowEmails.map((e) => e.trim()).filter((e) => e !== "");
    if (emails.length === 0 || allowBusy) {
      setAllowError("Enter at least one email allowed by Cloudflare Access.");
      return;
    }
    if (emails.length > 8) {
      setAllowError("At most 8 emails are allowed.");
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
      setAllowError(errorMessage(result.body, "Access allow policy could not be created."));
    } catch {
      setAllowEmails([""]);
      setAllowError("Access allow policy could not be created.");
    } finally {
      setAllowBusy(false);
    }
  }

  async function handleOAuthConnect(event: FormEvent) {
    event.preventDefault();
    const clientID = oauthClientID.trim();
    const clientSecret = oauthClientSecret.trim();
    if (clientID === "" || clientSecret === "" || oauthBusy) {
      setOauthError("Enter OAuth client ID and secret.");
      return;
    }
    setOauthBusy(true);
    setOauthError("");
    try {
      const storeResult = await setDomainOAuthClient(clientID, clientSecret, csrf);
      setOauthClientSecret("");
      if (storeResult.status !== 200) {
        setOauthError(errorMessage(storeResult.body, "OAuth client could not be stored."));
        return;
      }
      const startResult = await startDomainOAuth(csrf);
      if (startResult.status === 200 && typeof startResult.body.authorize_url === "string") {
        window.location.assign(startResult.body.authorize_url);
        return;
      }
      setOauthError(errorMessage(startResult.body, "OAuth connect could not start."));
    } catch {
      setOauthClientSecret("");
      setOauthError("OAuth connect could not start.");
    } finally {
      setOauthBusy(false);
    }
  }

  async function handleTLSIssue() {
    if (tlsBusy) {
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
      setTlsError(errorMessage(result.body, "TLS issuance failed."));
      refresh();
    } catch {
      setTlsError("TLS issuance failed.");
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
      setManualVerifyError(errorMessage(result.body, "Manual DNS verification failed."));
    } catch {
      setManualVerifyError("Manual DNS verification failed.");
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
      setManualAccessError(errorMessage(result.body, "Could not confirm manual Access."));
    } catch {
      setManualAccessError("Could not confirm manual Access.");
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
      setConfirmError("Type the exact hostname to close bootstrap.");
      return;
    }
    setConfirmBusy(true);
    setConfirmError("");
    try {
      const result = await confirmDomainReachable(csrf);
      if (result.status === 200 && result.body.ok === true) {
        setConfirmOpen(false);
        setConfirmTyped("");
        if (result.body.bootstrap_ufw_attempted && result.body.bootstrap_ufw_removed === false) {
          setConfirmError("Bootstrap closed, but the UFW removal helper did not succeed. Check firewall rules manually.");
        }
        refresh();
        return;
      }
      if (result.status === 401) {
        setConfirmError(sessionExpired);
        return;
      }
      setConfirmError(errorMessage(result.body, "Could not confirm console reachability."));
    } catch {
      setConfirmError("Could not confirm console reachability.");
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
  const resultAccess = status?.access ?? applyResult?.access;
  const resultBootstrapOpen = status?.bootstrap_still_open ?? applyResult?.bootstrap_still_open;
  const resultTunnelID = status?.tunnel_id ?? applyResult?.tunnel_id;
  const credential = status?.credential ?? "none";
  const tlsDb = status?.tls?.db ?? "not_issued";
  const tlsRS = status?.tls?.rs ?? status?.tls?.redis ?? "not_issued";
  const tlsDBReady = tlsDb === "issued" || tlsDb === "certificate_prepared";
  const tlsRSReady = tlsRS === "issued" || tlsRS === "certificate_prepared";
  const tlsRateLimitStep = status?.activity?.steps?.find(
    (step) => step.state === "failed" && step.failure_code === "rate_limited" && safeRetryAfter(step.retry_after),
  );
  const tlsRetryAfter = safeRetryAfter(tlsRateLimitStep?.retry_after);
  const tlsRetryAt = tlsRateLimitStep?.retry_after ? new Date(tlsRateLimitStep.retry_after).getTime() : 0;
  const tlsCooldownActive =
    tlsRateLimitStep?.retry_after !== undefined && tlsRetryAt > cooldownNow;

  useEffect(() => {
    if (!tlsCooldownActive) {
      return;
    }
    const delay = Math.min(Math.max(tlsRetryAt - Date.now() + 25, 25), 2_147_483_647);
    const timer = window.setTimeout(() => setCooldownNow(Date.now()), delay);
    return () => window.clearTimeout(timer);
  }, [cooldownNow, tlsCooldownActive, tlsRetryAt]);

  return (
    <article className="domain-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Domain & Network</h1>
            <p>
              Connect Cloudflare or save a manual DNS plan. Paste an API token once — the server reuses it for
              tunnel, DNS, Access, and Let&apos;s Encrypt. Credentials stay on the server and are never returned.
            </p>
          </div>
          <button type="button" className="text-button" onClick={refresh}>
            Refresh
          </button>
        </div>
      </header>

      {oauthResult === "connected" ? (
        <p className="muted-copy" role="status">
          Cloudflare OAuth is connected.
        </p>
      ) : null}
      {oauthResult === "failed" ? (
        <p className="form-warning" role="alert">
          Cloudflare OAuth did not finish. The previous authorization is unchanged. Start the connection again.
        </p>
      ) : null}
      {statusError ? (
        <p className="form-warning" role="alert">
          {statusError}
        </p>
      ) : null}

      {loading && status === null && !statusError ? (
        <p className="muted-copy" aria-live="polite">
          Loading domain status.
        </p>
      ) : null}

      {status && !statusError ? (
        <section className="panel" aria-labelledby="domain-status-heading">
          <h2 id="domain-status-heading">Status</h2>
          <dl className="fact-list domain-facts">
            <div>
              <dt>Configured</dt>
              <dd>{configured ? "Yes" : "No"}</dd>
            </div>
            {configured && status.zone ? (
              <div>
                <dt>Zone</dt>
                <dd className="bidi-isolate identifier">{displayText(status.zone)}</dd>
              </div>
            ) : null}
            {configured && status.origin_ip ? (
              <div>
                <dt>Origin IP</dt>
                <dd className="bidi-isolate identifier">{displayText(status.origin_ip)}</dd>
              </div>
            ) : null}
            {configured ? (
              <div>
                <dt>Credential</dt>
                <dd>{credential === "oauth" ? "Cloudflare OAuth" : credential === "api_token" ? "API token" : "None"}</dd>
              </div>
            ) : null}
            {configured ? (
              <div>
                <dt>Access</dt>
                <dd>
                  {accessAllow
                    ? "Allow policy configured"
                    : "Deny by default (add an allow policy)"}
                </dd>
              </div>
            ) : null}
            <div>
              <dt>Bootstrap</dt>
              <dd>{bootstrapOpen ? "Still open" : "Closed or not configured"}</dd>
            </div>
            {configured && (status.tunnel_id || resultTunnelID) ? (
              <div>
                <dt>Tunnel ID</dt>
                <dd className="bidi-isolate identifier">{displayText(status.tunnel_id ?? resultTunnelID ?? "")}</dd>
              </div>
            ) : null}
          </dl>
          {configured && (status.tunnel_id || resultTunnelID) ? (
            <p className="muted-copy">
              Tunnel ID is a Cloudflare resource identifier (also visible in the public CNAME), not a secret token.
            </p>
          ) : null}
          <DomainActivityPanel activity={status.activity} fallbackBusy={applyBusy || allowBusy || tlsBusy || confirmBusy} />
          {disconnectPending ? (
            <p className="form-error" role="status">
              Disconnect cleanup is pending on the server. Choose Disconnect again to finish it; other domain changes are paused.
            </p>
          ) : null}
          {configured && !disconnectPending && !isManual ? (
            <p className="muted-copy">
              The Cloudflare tunnel connector belongs on the Ubuntu server where you installed Redgres, not this
              browser. The installer enables cloudflared there; apply writes the token and the server starts the
              connector. Do not install cloudflared on Windows from the Cloudflare dashboard. Add an Access allow
              policy first, open the console hostname through Access, then use Console is reachable — close bootstrap.
            </p>
          ) : null}
          {configured ? (
            <ul className="domain-endpoint-cards" aria-label="Configured endpoints">
              {DOMAIN_ENDPOINTS.map((endpoint) => {
                const host =
                  endpoint.key === "console"
                    ? (status.hostname ?? status.hostnames?.console ?? "")
                    : (status.hostnames?.[endpoint.key] ?? "");
                const tlsStatus =
                  endpoint.key === "db" ? tlsDb : endpoint.key === "rs" ? tlsRS : undefined;
                return (
                  <DomainEndpointStatusCard
                    key={endpoint.key}
                    endpoint={endpoint}
                    hostname={host}
                    tlsStatus={tlsStatus}
                  />
                );
              })}
            </ul>
          ) : null}
          {configured && !disconnectPending && !accessAllow && isManual ? (
            <div className="panel-sub">
              <h3>3. Manual DNS and Access</h3>
              <p className="muted-copy">
                Complete the DNS records and Cloudflare Access steps below outside Redgres, then confirm when done.
              </p>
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
                      <span className="bidi-isolate identifier">{displayText(host)}</span>: {displayText(result)}
                    </li>
                  ))}
                </ul>
              ) : null}
              <div className="form-actions">
                <button type="button" className="text-button" disabled={manualVerifyBusy} onClick={() => void handleManualVerify()}>
                  Verify public DNS
                </button>
                <button type="button" className="primary-button" disabled={manualAccessBusy} onClick={() => void handleManualConfirmAccess()}>
                  Access configured manually
                </button>
              </div>
              {manualAccessError ? (
                <p className="form-error" role="alert">
                  {manualAccessError}
                </p>
              ) : null}
            </div>
          ) : null}
          {configured && !disconnectPending && !accessAllow && !isManual ? (
            <form className="panel-sub" onSubmit={handleAccessAllow} autoComplete="off">
              <h3>3. Access allow policy</h3>
              <p className="muted-copy">
                Add up to 8 emails allowed by Cloudflare Access for the tunnel hostnames (console, pgAdmin, Redis
                Insight).
              </p>
              <div className="field-stack">
                {allowEmails.map((email, index) => (
                  <label key={`access-email-${index}`} htmlFor={`domain-access-email-${index}`}>
                    Allowed email {index + 1}
                    <input
                      id={`domain-access-email-${index}`}
                      name={`access_email_${index}`}
                      type="email"
                      autoComplete="off"
                      value={email}
                      disabled={allowBusy}
                      onChange={(event) => {
                        const next = [...allowEmails];
                        next[index] = event.target.value;
                        setAllowEmails(next);
                        setAllowError("");
                      }}
                    />
                  </label>
                ))}
                {allowEmails.length < 8 ? (
                  <button
                    type="button"
                    className="text-button"
                    disabled={allowBusy}
                    onClick={() => setAllowEmails([...allowEmails, ""])}
                  >
                    Add another email
                  </button>
                ) : null}
              </div>
              {allowError ? (
                <p className="form-error" role="alert">
                  {allowError}
                </p>
              ) : null}
              <button type="submit" className="primary-button" disabled={allowBusy || allowEmails.every((e) => e.trim() === "")}>
                Add Access allow policy
              </button>
            </form>
          ) : null}
          {configured && !disconnectPending && accessAllow && !isManual && authMethod === "oauth" && credential !== "api_token" && credential !== "oauth" ? (
            <form className="panel-sub" onSubmit={handleOAuthConnect} autoComplete="off">
              <h3>4. Connect Cloudflare OAuth</h3>
              <p className="muted-copy">
                Create a self-hosted OAuth app in Cloudflare, paste client ID and secret, then connect. Redirect URI:{" "}
                <span className="bidi-isolate identifier">
                  https://{displayText(status.hostname ?? "console.example.com")}/api/v1/domain/oauth/callback
                </span>
              </p>
              <div className="field-stack">
                <label htmlFor="domain-oauth-client-id">OAuth client ID</label>
                <input
                  id="domain-oauth-client-id"
                  name="oauth_client_id"
                  autoComplete="off"
                  value={oauthClientID}
                  disabled={oauthBusy}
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
                  disabled={oauthBusy}
                  onChange={(event) => {
                    setOauthClientSecret(event.target.value);
                    setOauthError("");
                  }}
                />
              </div>
              {oauthError ? (
                <p className="form-error" role="alert">
                  {oauthError}
                </p>
              ) : null}
              <button type="submit" className="primary-button" disabled={oauthBusy || oauthClientID.trim() === "" || oauthClientSecret.trim() === ""}>
                Connect Cloudflare
              </button>
            </form>
          ) : null}
          {configured && !disconnectPending && accessAllow &&
          (((!tlsDBReady || !tlsRSReady) && status.dns_provider !== "manual") || bootstrapOpen) ? (
            <div className="domain-action-grid">
              {(!tlsDBReady || !tlsRSReady) && status.dns_provider !== "manual" ? (
                <div className="panel-sub">
                  <h3>4. Issue TLS certificates (db + rs)</h3>
                  <p className="muted-copy">
                    Uses the stored API token for DNS-01. A valid matching certificate is reused; a failed attempt adds
                    a safe reason and retry time to Recent activity.
                  </p>
                  {tlsError ? (
                    <p className="form-error" role="alert">
                      {tlsError}
                    </p>
                  ) : null}
                  <button
                    type="button"
                    className="primary-button"
                    disabled={tlsBusy || tlsCooldownActive || operationRunning}
                    onClick={() => void handleTLSIssue()}
                  >
                    {tlsCooldownActive && tlsRetryAfter ? `Retry after ${tlsRetryAfter}` : "Issue TLS certificates"}
                  </button>
                </div>
              ) : null}
              {bootstrapOpen ? (
                <div className="panel-sub">
                  <h3>5. Close bootstrap</h3>
                  <p className="muted-copy">
                    After the console opens through Tunnel + Access, close the temporary public listener. This cannot
                    be undone from the UI.
                  </p>
                  {confirmError && !confirmOpen ? (
                    <p className="form-error" role="alert">
                      {confirmError}
                    </p>
                  ) : null}
                  <button
                    ref={confirmButtonRef}
                    type="button"
                    className="primary-button"
                    disabled={confirmBusy}
                    onClick={() => {
                      setConfirmTyped("");
                      setConfirmError("");
                      setConfirmOpen(true);
                    }}
                  >
                    Console is reachable — close bootstrap
                  </button>
                </div>
              ) : null}
            </div>
          ) : null}
          {configured ? (
            <div className="domain-danger-zone">
              <h3>Remove this domain</h3>
              <p className="muted-copy">
                Disconnect deletes the saved tunnel, DNS, and Access objects for this zone. Type the console
                hostname to confirm. This cannot be undone from the UI.
              </p>
              <button
                ref={disconnectButtonRef}
                type="button"
                className="danger-button"
                onClick={() => {
                  setDisconnectConfirm("");
                  setDisconnectError("");
                  setDisconnectOpen(true);
                }}
              >
                Disconnect domain
              </button>
            </div>
          ) : null}
        </section>
      ) : null}

      {showWizard ? (
        <>
          <section className="panel" aria-labelledby="domain-provider-heading">
            <h2 id="domain-provider-heading">1. DNS provider</h2>
            <fieldset className="field-stack provider-fieldset">
              <label>
                <input
                  type="radio"
                  name="dns_provider"
                  value="cloudflare"
                  checked={dnsProvider === "cloudflare"}
                  onChange={() => setDnsProvider("cloudflare")}
                />
                Cloudflare (API token; automated tunnel + DNS)
              </label>
              <label>
                <input
                  type="radio"
                  name="dns_provider"
                  value="manual"
                  checked={dnsProvider === "manual"}
                  onChange={() => setDnsProvider("manual")}
                />
                Manual DNS (instructions only)
              </label>
            </fieldset>
          </section>

          {showCloudflareTokenWizard ? (
          <section className="panel" aria-labelledby="domain-token-heading">
            <h2 id="domain-token-heading">2. Cloudflare authorization</h2>
            <fieldset className="field-stack provider-fieldset">
              <legend className="muted-copy">Paste once. If you choose API token, Redgres will not ask for OAuth after apply.</legend>
              <label>
                <input
                  type="radio"
                  name="cloudflare_auth"
                  value="api_token"
                  checked={authMethod === "api_token"}
                  onChange={() => setAuthMethod("api_token")}
                />
                API token — paste once; reused for DNS, Access, and Let&apos;s Encrypt
              </label>
              <label>
                <input
                  type="radio"
                  name="cloudflare_auth"
                  value="oauth"
                  checked={authMethod === "oauth"}
                  onChange={() => setAuthMethod("oauth")}
                />
                OAuth — after the console hostname is live
              </label>
            </fieldset>
            {authMethod === "oauth" ? (
              <p className="muted-copy">
                OAuth cannot add the domain from this bootstrap URL. Use an API token to apply, then the live console
                hostname can complete OAuth if you still want it.
              </p>
            ) : (
            <>
            <p className="muted-copy">
              Create a custom token scoped to your zone with the permissions below. Redgres stores it server-side only
              and reuses it after apply.
            </p>
            <ul className="domain-token-permissions">
              {CLOUDFLARE_TOKEN_PERMISSIONS.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
            <ul className="cloudflare-token-links">
              <li>
                <a href={CLOUDFLARE_DASHBOARD_LINKS.createToken} target="_blank" rel="noreferrer">
                  Create API token
                </a>
              </li>
              <li>
                <a href={CLOUDFLARE_DASHBOARD_LINKS.tunnels} target="_blank" rel="noreferrer">
                  Cloudflare Tunnels
                </a>
              </li>
              <li>
                <a href={CLOUDFLARE_DASHBOARD_LINKS.accessApps} target="_blank" rel="noreferrer">
                  Access applications
                </a>
              </li>
            </ul>
            <form onSubmit={handleTokenSubmit} autoComplete="off">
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
                  disabled={tokenBusy}
                  onChange={(event) => {
                    setToken(event.target.value);
                    setTokenSaved(false);
                    setTokenError("");
                  }}
                  aria-invalid={tokenError ? true : undefined}
                />
              </div>
              {tokenError ? (
                <p className="form-error" role="alert">
                  {tokenError}
                </p>
              ) : null}
              {tokenSaved ? (
                <p className="muted-copy" role="status">
                  Token stored on the server. It is not shown again.
                </p>
              ) : null}
              <button type="submit" className="primary-button" disabled={tokenBusy || token.trim() === ""}>
                Store token
              </button>
            </form>
            </>
            )}
          </section>
          ) : null}

          <section className="panel" aria-labelledby="domain-apply-heading">
            <h2 id="domain-apply-heading">{dnsProvider === "manual" ? "2. Save hostname plan" : "3. Apply tunnel and DNS"}</h2>
            <p className="muted-copy">
              {dnsProvider === "manual"
                ? "Records and Access steps below as operator instructions; Redgres does not mutate Cloudflare in manual mode."
                : "Creates a remotely managed tunnel with ingress for console, pgAdmin, and Redis Insight; grey-cloud db/rs A or AAAA records; proxied CNAMEs for tunnel hostnames; and deny-by-default Access apps."}
            </p>
            <form onSubmit={handleApply} autoComplete="off">
              <div className="field-stack">
                <label htmlFor="domain-zone">Zone</label>
                <input
                  id="domain-zone"
                  name="zone"
                  autoComplete="off"
                  value={zone}
                  disabled={applyBusy}
                  onChange={(event) => handleZoneChange(event.target.value)}
                  placeholder="example.com"
                />
                <label htmlFor="domain-origin-ip">Origin IP (grey-cloud A or AAAA for db and rs)</label>
                <input
                  id="domain-origin-ip"
                  name="origin_ip"
                  autoComplete="off"
                  value={originIP}
                  disabled={applyBusy}
                  onChange={(event) => setOriginIP(event.target.value)}
                  placeholder="203.0.113.10"
                />
              </div>
              <ul className="domain-endpoint-cards" aria-label="Endpoint hostnames">
                {DOMAIN_ENDPOINTS.map((endpoint) => (
                  <DomainEndpointWizardCard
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
                    disabled={applyBusy}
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
              {dnsProvider === "cloudflare" && authMethod === "oauth" ? (
                <p className="muted-copy">
                  OAuth cannot add the domain from this bootstrap URL. Switch back to API token to apply.
                </p>
              ) : null}
              {!tokenSaved && dnsProvider === "cloudflare" && authMethod === "api_token" ? (
                <p className="muted-copy">
                  If this host has no Cloudflare API token yet, store one above first. Apply uses the server-side file
                  (it is not re-checked in this browser session).
                </p>
              ) : null}
              <button ref={applyButtonRef} type="submit" className="primary-button" disabled={!canApply}>
                {dnsProvider === "manual" ? "Save manual plan" : "Apply domain"}
              </button>
            </form>
          </section>
        </>
      ) : null}

      {applyResult ? (
        <section className="panel" aria-labelledby="domain-apply-result-heading">
          <h2 id="domain-apply-result-heading">Apply result</h2>
          <dl className="fact-list">
            <div>
              <dt>Zone</dt>
              <dd className="bidi-isolate identifier">{displayText(applyResult.zone ?? "")}</dd>
            </div>
            <div>
              <dt>Hostname</dt>
              <dd className="bidi-isolate identifier">{displayText(applyResult.hostname ?? "")}</dd>
            </div>
            {resultTunnelID ? (
              <div>
                <dt>Tunnel ID</dt>
                <dd className="bidi-isolate identifier">{displayText(resultTunnelID)}</dd>
              </div>
            ) : null}
            <div>
              <dt>Access</dt>
              <dd>
                {resultAccess === "allow"
                  ? "Allow policy configured"
                  : resultAccess === "deny_by_default"
                    ? "Deny by default (add an allow policy)"
                    : displayText(resultAccess ?? "")}
              </dd>
            </div>
            <div>
              <dt>Bootstrap</dt>
              <dd>{resultBootstrapOpen ? "Still open" : "Closed or not configured"}</dd>
            </div>
          </dl>
          <p className="muted-copy">
            Tunnel ID is a Cloudflare resource identifier (also visible in the public CNAME), not a secret token.
          </p>
        </section>
      ) : null}

      {replaceTitles.length > 0 && showWizard ? (
        <HostnameConfirmDialog
          title="Replace existing Cloudflare entries"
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
          onConfirm={() => {
            setReplaceTyped("");
            void submitApply(true);
          }}
        />
      ) : null}

      {disconnectOpen && configured && status?.hostname ? (
        <HostnameConfirmDialog
          title="Disconnect domain"
          description={
            <>
              Deletes only the tunnel, DNS record, and Access app Redgres created for{" "}
              <span className="bidi-isolate identifier">{displayText(status.hostname)}</span>. Unrelated zone records are
              not touched. This address stops working. To open the console again, run{" "}
              <code>ssh -L 8790:127.0.0.1:8790 root@your-server</code> and open <code>http://127.0.0.1:8790</code>. Type
              the exact hostname to confirm.
            </>
          }
          hostname={status.hostname}
          confirmation={disconnectConfirm}
          error={disconnectError}
          submitting={disconnectBusy}
          submitLabel="Disconnect"
          restoreFocusRef={disconnectButtonRef}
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
          title="Close bootstrap listener"
          description={
            <>
              Closes the temporary public bootstrap port. Use this only after{" "}
              <span className="bidi-isolate identifier">{displayText(status.hostname)}</span> opens through Tunnel +
              Access. Type the exact hostname to confirm — this cannot be undone from the UI.
            </>
          }
          hostname={status.hostname}
          confirmation={confirmTyped}
          error={confirmError}
          submitting={confirmBusy}
          submitLabel="Close bootstrap"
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

function endpointCardClass(rail?: DomainEndpointDef["rail"]): string {
  const classes = ["domain-endpoint-card"];
  if (rail === "postgres") {
    classes.push("domain-endpoint-card-postgres");
  } else if (rail === "redis") {
    classes.push("domain-endpoint-card-redis");
  } else if (rail === "console") {
    classes.push("domain-endpoint-card-console");
  }
  return classes.join(" ");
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
    <div className="domain-activity" aria-live="polite">
      <div className="domain-activity-heading">
        <span>Recent activity</span>
        <h3>{activityTitle(activity?.operation)}</h3>
      </div>
      <p className="muted-copy">
        Safe operation log. Tokens, emails, passwords, hostnames, and raw errors are omitted.
      </p>
      {visible.length === 0 ? (
        <p className="muted-copy">Waiting for the server to report the next step.</p>
      ) : (
        <ol className="domain-activity-list">
          {visible.map((row) => (
            <li key={row.key} className={`domain-activity-item is-${row.raw.state ?? "pending"}`}>
              <span className="domain-activity-state">{row.state}</span>
              <span className="domain-activity-copy">
                <span className="bidi-isolate">{displayText(row.label)}</span>
                {row.failure ? <span className="domain-activity-detail">{row.failure}</span> : null}
              </span>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

function DomainEndpointStatusCard({
  endpoint,
  hostname,
  tlsStatus,
}: {
  endpoint: DomainEndpointDef;
  hostname: string;
  tlsStatus?: string;
}) {
  return (
    <li className={endpointCardClass(endpoint.rail)}>
      <h3>{endpoint.title}</h3>
      <p className="endpoint-routing">{endpoint.routing}</p>
      <p className="endpoint-hostname bidi-isolate identifier">
        {hostname ? displayText(hostname) : "—"}
      </p>
      {tlsStatus ? (
        <p className="muted-copy">
          TLS: {tlsStatusLabel(endpoint, tlsStatus)}
        </p>
      ) : null}
    </li>
  );
}

function DomainEndpointWizardCard({
  endpoint,
  value,
  disabled,
  onChange,
}: {
  endpoint: DomainEndpointDef;
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const inputId = `domain-endpoint-${endpoint.key}`;
  return (
    <li className={endpointCardClass(endpoint.rail)}>
      <h3>{endpoint.title}</h3>
      <p className="muted-copy">{endpoint.description}</p>
      <p className="endpoint-routing">{endpoint.routing}</p>
      <label htmlFor={inputId}>
        Hostname
        <input
          id={inputId}
          name={`endpoint_${endpoint.key}`}
          autoComplete="off"
          value={value}
          disabled={disabled}
          placeholder={endpoint.placeholder}
          onChange={(event) => onChange(event.target.value)}
        />
      </label>
    </li>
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
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const confirmId = useId();
  const errorId = useId();
  useFocusTrap(dialogRef, true, restoreFocusRef);

  const canSubmit = confirmation === hostname && !submitting;

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (!canSubmit) {
      return;
    }
    onConfirm();
  }

  return (
    <div className="search-backdrop">
      <div
        ref={dialogRef}
        className="search-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={submitting}
        onKeyDown={(event) => {
          if (event.key === "Escape" && !submitting) {
            event.stopPropagation();
            onCancel();
          }
        }}
      >
        <h2 id={titleId}>{title}</h2>
        <p>{description}</p>
        <form onSubmit={handleSubmit} autoComplete="off">
          <div className="field-stack">
            <label htmlFor={confirmId}>Confirm hostname</label>
            <input
              id={confirmId}
              name="hostname_confirmation"
              autoComplete="off"
              value={confirmation}
              disabled={submitting}
              onChange={(event) => onConfirmationChange(event.target.value)}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? errorId : undefined}
            />
          </div>
          {error ? (
            <p id={errorId} className="form-error" role="alert">
              {error}
            </p>
          ) : null}
          <div className="form-actions">
            <button type="button" className="text-button" disabled={submitting} onClick={onCancel}>
              Cancel
            </button>
            <button type="submit" className="danger-button" disabled={!canSubmit}>
              {submitLabel}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
