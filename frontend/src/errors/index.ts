import type { Translator } from "@/i18n";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { englishServerMessage } from "./server-message-lookup";

export type AppErrorCode =
  | "NETWORK_ERROR"
  | "RATE_LIMITED"
  | "UNAUTHORIZED"
  | "PERMISSION_DENIED"
  | "NOT_FOUND"
  | "HOST_OFFLINE"
  | "AGENT_UNAVAILABLE"
  | "AI_UNAVAILABLE"
  | "AI_PROVIDER_AUTH"
  | "AI_PROVIDER_QUOTA"
  | "AI_PROVIDER_MODEL"
  | "AI_PROVIDER_TIMEOUT"
  | "REQUEST_TIMEOUT"
  | "INVALID_REQUEST"
  | "SERVER_ERROR"
  | "OPERATION_FAILED"
  | "UNKNOWN_ERROR";

export interface AppError {
  code: AppErrorCode;
  status?: number;
  message?: string;
}

export interface SafeErrorDetails extends AppError {
  reason: string;
  requestId?: string;
  suggestion: string;
}

type ErrorLike = { message?: unknown; status?: unknown; body?: unknown };

function errorText(error: unknown) {
  if (typeof error === "string") return error;
  if (!error || typeof error !== "object") return "";
  const candidate = error as ErrorLike;
  const body =
    candidate.body && typeof candidate.body === "object"
      ? (candidate.body as Record<string, unknown>)
      : undefined;
  const bodyError = body?.error;
  const bodyText =
    typeof bodyError === "string"
      ? bodyError
      : bodyError && typeof bodyError === "object"
        ? String(
            (bodyError as Record<string, unknown>).message ||
              (bodyError as Record<string, unknown>).code ||
              "",
          )
        : "";
  const candidateMessage = String(candidate.message || "");
  // Generated V8 clients attach the already-sanitized response message to
  // body. Prefer it when the transport prefix is the only client detail so
  // actionable target states are visible to the user.
  if (body?.message && /request failed\b/i.test(candidateMessage))
    return String(body.message);
  return String(candidateMessage || body?.message || bodyText || body?.code || "");
}

function errorStatus(error: unknown, message: string) {
  if (error && typeof error === "object") {
    const status = Number((error as ErrorLike).status);
    if (Number.isFinite(status) && status > 0) return status;
  }
  return Number(message.match(/\b([45]\d{2})\b/)?.[1] || 0) || undefined;
}

function requestId(error: unknown) {
  if (!error || typeof error !== "object") return undefined;
  const candidate = error as ErrorLike & {
    requestId?: unknown;
    headers?: unknown;
  };
  if (typeof candidate.requestId === "string" && candidate.requestId.trim())
    return candidate.requestId.trim();
  const headers = candidate.headers;
  if (headers && typeof headers === "object") {
    const value = (headers as Record<string, unknown>)["x-request-id"];
    if (typeof value === "string" && value.trim()) return value.trim();
  }
  const body =
    candidate.body && typeof candidate.body === "object"
      ? (candidate.body as Record<string, unknown>)
      : undefined;
  const value = body?.requestId || body?.request_id;
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function safeReason(message: string, fallback: string) {
  const sanitized = message
    .replace(
      /(?:authorization|bearer|token|password|secret|api[_-]?key|private[_-]?key|credential)\s*[:=]\s*\S+/gi,
      "[redacted]",
    )
    .replace(/\b(?:sk|pk)-[A-Za-z0-9_-]{12,}\b/g, "[redacted]")
    .replace(/\s+/g, " ")
    .trim();
  if (
    !sanitized ||
    /<html|<!doctype|stack trace| at [\w./\\-]+:\d+/i.test(sanitized) ||
    /\b429\b|rate\s*limit|too\s*many\s*requests/i.test(sanitized) ||
    /^(?:v8|core|api) request failed\b/i.test(sanitized) ||
    /^(?:permission denied|authentication required|invalid host metadata|invalid host request|host access denied|host could not be saved)$/i.test(
      sanitized,
    )
  )
    return fallback;
  // Long server explanations (for example a failed image pull) are the most
  // useful part of an error; keep their start rather than dropping them.
  return sanitized.length > 240 ? `${sanitized.slice(0, 239)}…` : sanitized;
}

export function toAppError(error: unknown): AppError {
  const message = errorText(error);
  const lower = message.toLowerCase();
  const status = errorStatus(error, message);
  if (
    lower.includes("provider authentication") ||
    lower.includes("provider auth") ||
    lower.includes("invalid api key") ||
    lower.includes("invalid_api_key")
  )
    return { code: "AI_PROVIDER_AUTH", status, message };
  if (status === 429 || lower.includes("rate limit") || lower.includes("too many requests"))
    return { code: "RATE_LIMITED", status: 429, message };
  if (
    lower.includes("provider quota") ||
    lower.includes("quota exceeded") ||
    lower.includes("credit exhausted") ||
    lower.includes("credit_exhausted") ||
    lower.includes("insufficient_quota")
  )
    return { code: "AI_PROVIDER_QUOTA", status, message };
  if (lower.includes("provider model") || lower.includes("model unavailable"))
    return { code: "AI_PROVIDER_MODEL", status, message };
  if (lower.includes("provider request timed out"))
    return { code: "AI_PROVIDER_TIMEOUT", status, message };
  // Host operations, transfers and SSH also time out; only AI-specific
  // wording is reported as an AI problem. A long message that merely quotes
  // a lower-level timeout is an explained failure, not a slow request.
  if ((lower.includes("timeout") || lower.includes("timed out")) && message.length <= 80)
    return { code: "REQUEST_TIMEOUT", status, message };
  if (
    !status &&
    (lower.includes("network") ||
      lower.includes("fetch") ||
      lower.includes("failed to fetch"))
  )
    return { code: "NETWORK_ERROR", message };
  if (status === 401) return { code: "UNAUTHORIZED", status, message };
  if (status === 403) return { code: "PERMISSION_DENIED", status, message };
  if (status === 404) return { code: "NOT_FOUND", status, message };
  if (status === 400 || status === 422)
    return { code: "INVALID_REQUEST", status, message };
  if (status === 408 || status === 504)
    return { code: "REQUEST_TIMEOUT", status, message };
  // The host ran the command and it failed: that is the host's answer, not
  // an unavailable server, and retrying later will not change it.
  if (lower.startsWith("host operation failed")) return { code: "OPERATION_FAILED", status, message };
  // An Agent that is away answers 503: that is the host being offline, not
  // the panel failing.
  if (lower.includes("agent is offline")) return { code: "HOST_OFFLINE", status, message };
  if (status && status >= 500) return { code: "SERVER_ERROR", status, message };
  if (lower.includes("offline")) return { code: "HOST_OFFLINE", message };
  if (lower.includes("agent")) return { code: "AGENT_UNAVAILABLE", message };
  // Whole words only: "failed" or "detail" must not read as "AI".
  if (/\bai\b/.test(lower) || lower.includes("ai provider"))
    return { code: "AI_UNAVAILABLE", message };
  return { code: "UNKNOWN_ERROR", status, message };
}

export function errorMessage(error: unknown, t: Translator) {
  const appError = toAppError(error);
  const messages: Record<AppErrorCode, string> = {
    NETWORK_ERROR: t("errors.network"),
    RATE_LIMITED: t("errors.rateLimited"),
    UNAUTHORIZED: t("errors.unauthorized"),
    PERMISSION_DENIED: t("errors.forbidden"),
    NOT_FOUND: t("errors.notFound"),
    HOST_OFFLINE: t("errors.hostOffline"),
    AGENT_UNAVAILABLE: t("errors.agent"),
    AI_UNAVAILABLE: t("errors.ai"),
    AI_PROVIDER_AUTH: t("errors.providerAuth"),
    AI_PROVIDER_QUOTA: t("errors.providerQuota"),
    AI_PROVIDER_MODEL: t("errors.providerModel"),
    AI_PROVIDER_TIMEOUT: t("errors.providerTimeout"),
    REQUEST_TIMEOUT: t("errors.timeout"),
    INVALID_REQUEST: t("errors.invalidRequest"),
    SERVER_ERROR: t("errors.server"),
    OPERATION_FAILED: t("errors.operationFailed"),
    UNKNOWN_ERROR: t("errors.unknown"),
  };
  // A failed fetch on a remote plain-HTTP panel is usually a dropped link or a
  // local proxy; it can also be a tab left open after the panel moved to
  // HTTPS. The page cannot tell which, so the message names both.
  if (appError.code === "NETWORK_ERROR" && typeof window !== "undefined" && window.location?.protocol === "http:" && !/^(localhost|127\.|\[::1\]$)/.test(window.location.hostname))
    return t("errors.networkHttps");
  const generic = messages[appError.code];
  const reason = stripErrorWrapper(
    appError.code === "NETWORK_ERROR" || appError.code === "RATE_LIMITED"
      ? ""
      : safeReason(appError.message || "", ""),
  );
  if (!reason || reason === generic || /^request timed out after \d+ms$/.test(reason)) return generic;
  const cjk = /[一-鿿]/;
  // Some server errors come in both languages, "中文 / English" (the licence,
  // the K8s fixes): only the reader's half is shown.
  const pair = reason.match(/^(.*[一-鿿].*?) \/ ([A-Za-z][^一-鿿]*)$/s);
  if (pair) return cjk.test(generic) ? pair[1] : pair[2];
  // Known English phrases from the Agents and the Docker broker read in Chinese
  // in the Chinese interface (found in acceptance, r390).
  const shown = cjk.test(generic) ? chineseErrorPhrases(reason) : reason;
  if (cjk.test(shown)) {
    // The server already explained it in Chinese: the generic heading in
    // front ("请求参数无效。: …") only repeats the category.
    if (cjk.test(generic)) return shown;
    // An English reader gets the panel's English for it, or the category
    // with the server's words kept for reference.
    return englishServerMessage(reason) || `${generic.replace(/[。.]$/, "")} (${reason})`;
  }
  return `${generic.replace(/[。.]$/, "")}：${reason}`;
}

// Category prefixes the backend wraps its own explanation in ("invalid
// kubernetes request: 存储类型 local-path 不能扩容").
const ERROR_WRAPPERS = /^(host operation failed|invalid kubernetes request|kubernetes access denied|kubernetes cluster is unavailable|kubernetes API path is not allowed|the cluster is not reachable|kubernetes)\s*:\s*/i;

function stripErrorWrapper(reason: string) {
  let value = reason.trim();
  for (let i = 0; i < 3 && ERROR_WRAPPERS.test(value); i++) value = value.replace(ERROR_WRAPPERS, "");
  return value;
}

export function errorDetails(error: unknown, t: Translator): SafeErrorDetails {
  const appError = toAppError(error);
  return {
    ...appError,
    // The same words a toast would show: the server's reason in the
    // interface language (known English phrases read in Chinese), or the
    // category when the server gave none worth showing.
    reason: errorMessage(error, t),
    requestId: requestId(error),
    suggestion: t("errors.retrySuggestion"),
  };
}

/**
 * The error for an answer that came back `{ success: false }`: the server's
 * own explanation when it gave one, the generic wording only otherwise.
 */
export function responseError(response: unknown, t: Translator) {
  const body = response && typeof response === "object" ? (response as Record<string, unknown>) : {};
  const nested = body.error && typeof body.error === "object" ? (body.error as Record<string, unknown>).message : undefined;
  const text = [body.message, body.error, nested].find((value): value is string => typeof value === "string" && value.trim() !== "");
  return new Error(text || t("core.operationFailed"));
}
