import { DEMO_MODE } from "@/demo/config";
/**
 * Pure helpers for the project-detail workspace.
 * Framework-agnostic so node:test / tsx can import them directly.
 */

export const CONTAINER_STATUS_COLORS: Record<string, string> = {
  running: "green",
  starting: "gold",
  stopping: "orange",
  stopped: "default",
};

export const CONTAINER_STATUS_LABELS: Record<string, string> = {
  running: "running",
  starting: "starting",
  stopping: "stopping",
  stopped: "stopped",
};

export const BUILD_STATUS_COLORS: Record<string, string> = {
  pending: "orange",
  building: "blue",
  success: "green",
  failed: "red",
};

export const BUILD_STATUS_LABELS: Record<string, string> = {
  pending: "pending",
  building: "building",
  success: "success",
  failed: "failed",
};

/** Default credentials/records poll interval (ms). */
export const RECORDS_POLL_INTERVAL_MS = 30000;

/** Public service port boundaries (aligned with backend platform/ports.go). */
export const MIN_PUBLIC_PORT = 1;
export const MAX_PUBLIC_PORT = 65535;
export const DEFAULT_PUBLIC_PORT = 8080;

/** Ports blocked by browsers (ERR_UNSAFE_PORT); mirrors platform/ports.go. */
export const BROWSER_BLOCKED_PORTS: ReadonlySet<number> = new Set([
  6000,
  6665,
  6666,
  6667,
  6668,
  6669,
  10080,
]);

export type PublicPortError = "required" | "range" | "unsafe";

/** Validate a user-supplied project port using the same rules as the backend. */
export function validatePublicPort(raw: string | number): PublicPortError | null {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) return "required";
  if (!/^\d+$/.test(trimmed)) return "range";
  const port = Number(trimmed);
  if (!Number.isInteger(port) || port < MIN_PUBLIC_PORT || port > MAX_PUBLIC_PORT) {
    return "range";
  }
  if (BROWSER_BLOCKED_PORTS.has(port)) {
    return "unsafe";
  }
  return null;
}

export type ProjectDeploymentAccess = {
  runtime_url?: string;
  actual_status?: string;
};

export type ProjectAccessFields = {
  use_https?: boolean;
  port?: number | string;
  frontend_route?: string;
  /** When the project is on Agents, prefer a deployment runtime_url over host:port. */
  deployments?: ProjectDeploymentAccess[];
};

function pickAgentRuntimeUrl(
  deployments: ProjectDeploymentAccess[] | undefined,
): string {
  if (!deployments?.length) return "";
  const trimmed = (d: ProjectDeploymentAccess) =>
    (d.runtime_url || "").trim().replace(/\/+$/, "");
  const running = deployments.find(
    (d) => trimmed(d) && (d.actual_status || "").toLowerCase() === "running",
  );
  if (running) return trimmed(running);
  const any = deployments.find((d) => trimmed(d));
  return any ? trimmed(any) : "";
}

export type ProjectRuntimeStatusFields = {
  container_status?: string;
  deployments?: ProjectDeploymentAccess[];
};

export type ProjectPrimaryActionFields = ProjectRuntimeStatusFields & {
  run_mode?: string;
  build_status?: string;
  docker_image?: string;
  agent_ids?: (number | string)[];
};

export type ProjectPrimaryAction =
  | "manage"
  | "stop"
  | "building"
  | "build"
  | "rebuild"
  | "start-container"
  | "start-local";

/** True when the project is (or will be) hosted on remote Agents. */
export function isProjectAgentHosted(
  project: Pick<ProjectPrimaryActionFields, "deployments" | "agent_ids"> = {},
): boolean {
  if ((project.deployments || []).length > 0) return true;
  return (project.agent_ids || []).some(
    (id) => String(id) !== "platform" && Number(id) > 0,
  );
}

/**
 * The single primary runtime action shown in the project list.
 * Docker projects without a usable image must be built before they can start.
 */
export function getProjectPrimaryAction(
  project: ProjectPrimaryActionFields = {},
): ProjectPrimaryAction {
  if (isProjectAgentHosted(project)) return "manage";

  const runtimeStatus = getProjectRuntimeStatus(project);
  if (
    runtimeStatus === "running" ||
    runtimeStatus === "starting" ||
    runtimeStatus === "stopping"
  ) {
    return "stop";
  }

  if (project.run_mode === "local") return "start-local";

  const buildStatus = (project.build_status || "").toLowerCase();
  const hasImage = Boolean((project.docker_image || "").trim());

  if (buildStatus === "building") return "building";
  if (buildStatus === "failed") return "rebuild";
  if (buildStatus === "pending" || !hasImage) return "build";

  // Legacy rows may predate build_status; a usable image is enough to start.
  return "start-container";
}

/**
 * Effective runtime status for list/detail badges.
 * Agent-hosted projects keep container_status=stopped on the control plane;
 * prefer deployment actual_status when deployments exist.
 */
export function getProjectRuntimeStatus(
  project: ProjectRuntimeStatusFields = {},
): string {
  const deps = project.deployments || [];
  if (deps.length > 0) {
    const statuses = deps.map((d) => (d.actual_status || "").toLowerCase());
    if (statuses.some((s) => s === "running")) return "running";
    if (statuses.some((s) => s === "starting" || s === "pending")) {
      return "starting";
    }
    if (statuses.some((s) => s === "stopping")) return "stopping";
    return "stopped";
  }
  return (project.container_status || "stopped").toLowerCase();
}

/** Build the public access URL for a running project. */
export function buildAccessUrl(
  project: ProjectAccessFields = {},
  hostname = "localhost",
): string {
  const agentURL = pickAgentRuntimeUrl(project.deployments);
  if (agentURL) {
    return agentURL;
  }

  const raw = project.frontend_route;
  let routePath = "";
  if (raw && raw !== "/") {
    routePath = raw.startsWith("/") ? raw : `/${raw}`;
  }
  if (DEMO_MODE) {
    return `https://console.example.com${routePath}`;
  }
  const protocol = project.use_https ? "https:" : "http:";
  const port = project.port || 8080;
  return `${protocol}//${hostname}:${port}${routePath}`;
}

export function getContainerStatusColor(status?: string): string {
  return (status && CONTAINER_STATUS_COLORS[status]) || "default";
}

export function getContainerStatusLabel(status?: string): string {
  return (status && CONTAINER_STATUS_LABELS[status]) || "unknown";
}

export function getBuildStatusColor(status?: string): string {
  return (status && BUILD_STATUS_COLORS[status]) || "default";
}

export function getBuildStatusLabel(status?: string): string {
  return (status && BUILD_STATUS_LABELS[status]) || "unknown";
}

/** Strip ANSI / control noise and normalize newlines for runtime logs. */
export function normalizeRuntimeLog(log: unknown): string {
  if (!log) return "";

  const ansiEscapePattern = new RegExp(String.raw`\u001b\[[0-9;?]*[ -/]*[@-~]`, "g");
  const controlCharPattern = new RegExp(
    String.raw`[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]`,
    "g",
  );
  const dockerTimestampPattern =
    /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z\s*/gm;

  return String(log)
    .replace(ansiEscapePattern, "")
    .replace(controlCharPattern, "")
    .replace(dockerTimestampPattern, "")
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .trimEnd();
}
