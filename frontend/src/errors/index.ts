import type { Translator } from "@/i18n";

export type AppErrorCode = "NETWORK_ERROR" | "UNAUTHORIZED" | "PERMISSION_DENIED" | "NOT_FOUND" | "HOST_OFFLINE" | "AGENT_UNAVAILABLE" | "AI_UNAVAILABLE" | "INVALID_REQUEST" | "SERVER_ERROR" | "UNKNOWN_ERROR";

export interface AppError {
  code: AppErrorCode;
  status?: number;
  message?: string;
}

export function toAppError(error: unknown): AppError {
  const message = error instanceof Error ? error.message : typeof error === "string" ? error : "";
  const status = Number(message.match(/\b([45]\d{2})\b/)?.[1] || 0) || undefined;
  if (!status && (message.toLowerCase().includes("network") || message.toLowerCase().includes("fetch"))) return { code: "NETWORK_ERROR", message };
  if (status === 401) return { code: "UNAUTHORIZED", status, message };
  if (status === 403) return { code: "PERMISSION_DENIED", status, message };
  if (status === 404) return { code: "NOT_FOUND", status, message };
  if (status === 400) return { code: "INVALID_REQUEST", status, message };
  if (status && status >= 500) return { code: "SERVER_ERROR", status, message };
  if (message.toLowerCase().includes("offline")) return { code: "HOST_OFFLINE", message };
  if (message.toLowerCase().includes("agent")) return { code: "AGENT_UNAVAILABLE", message };
  if (message.toLowerCase().includes("ai") || message.toLowerCase().includes("provider")) return { code: "AI_UNAVAILABLE", message };
  return { code: "UNKNOWN_ERROR", status, message };
}

export function errorMessage(error: unknown, t: Translator) {
  const appError = toAppError(error);
  const messages: Record<AppErrorCode, string> = {
    NETWORK_ERROR: t("errors.network"),
    UNAUTHORIZED: t("errors.unauthorized"),
    PERMISSION_DENIED: t("errors.forbidden"),
    NOT_FOUND: t("errors.notFound"),
    HOST_OFFLINE: t("errors.hostOffline"),
    AGENT_UNAVAILABLE: t("errors.agent"),
    AI_UNAVAILABLE: t("errors.ai"),
    INVALID_REQUEST: t("errors.invalidRequest"),
    SERVER_ERROR: t("errors.server"),
    UNKNOWN_ERROR: t("errors.unknown"),
  };
  return messages[appError.code];
}
