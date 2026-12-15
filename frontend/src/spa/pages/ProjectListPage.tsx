"use client";

import {
  FormEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Link } from "react-router-dom";

import { Box, Check, CheckCircle2, Copy, Plus, RefreshCw, Terminal, XCircle } from "lucide-react";
import { api } from "@/api";
import { isAdminRole, useAuthStore } from "@/auth/auth-store";
import { useI18n } from "@/i18n";
import {
  buildAccessUrl,
  DEFAULT_PUBLIC_PORT,
  getProjectPrimaryAction,
  getProjectRuntimeStatus,
  isProjectAgentHosted as isAgentHosted,
  MAX_PUBLIC_PORT,
  MIN_PUBLIC_PORT,
  validatePublicPort,
} from "@/utils/projectDetailHelpers";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { FileUpload } from "@/components/ui/file-upload";
import { MultiSelect } from "@/components/ui/multi-select";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";

type Robot = { id: number; name: string };
type Agent = {
  id: number;
  name: string;
  hostname?: string;
  agent_id?: string;
  status?: string;
};
type QrRelayOption = { id: number; name: string; slug?: string; enabled?: boolean };
type PageBuilderOption = { id: number; name: string; url?: string };

type RuntimeCheckItem = {
  ok: boolean;
  summary: string;
  detail?: string;
  suggestion?: string;
  latency_ms?: number;
};

type RuntimeEnvReport = {
  checked_at: string;
  docker: RuntimeCheckItem;
  flask: RuntimeCheckItem;
};

export type ProjectRow = {
  id: number;
  name: string;
  run_mode?: string;
  frontend_route?: string;
  login_url?: string;
  port?: number;
  use_https?: boolean;
  has_ssl_cert?: boolean;
  container_status?: string;
  container_id?: string;
  build_status?: string;
  docker_image?: string;
  robot_ids?: number[];
  agent_ids?: number[];
  robots?: Robot[];
  qr_relay_id?: number | null;
  deployments?: {
    id?: number;
    runtime_url?: string;
    actual_status?: string;
    runtime_port?: number;
  }[];
};

const PLATFORM = "platform";
const NAME_RE = /^[A-Za-z0-9-]+$/;

function projectRunMode(record: ProjectRow) {
  return record.run_mode === "local" ? "local" : "docker";
}

function isLocalProject(record: ProjectRow) {
  return (
    projectRunMode(record) === "local" ||
    String(record.container_id || "").startsWith("local:")
  );
}

function extractError(err: unknown, fallback: string) {
  const ax = err as {
    response?: {
      status?: number;
      data?: Record<string, unknown> | string;
    };
    message?: string;
  };
  const data = ax.response?.data;
  if (typeof data === "string" && data) return data;
  if (data && typeof data === "object") {
    if (typeof data.msg === "string") return data.msg;
    if (typeof data.error === "string") return data.error;
    if (typeof data.message === "string") return data.message;
    const firstKey = Object.keys(data)[0];
    const first = firstKey ? data[firstKey] : undefined;
    if (Array.isArray(first) && typeof first[0] === "string") return first[0];
  }
  return ax.message || fallback;
}

type FormState = {
  name: string;
  run_mode: "docker" | "local";
  frontend_route: string;
  login_url: string;
  use_https: boolean;
  port: string;
  robots: number[];
  agent_ids: (number | string)[];
  qr_relay_id: string;
  phishing_page_id: string;
};

const emptyForm = (): FormState => ({
  name: "",
  run_mode: "docker",
  frontend_route: "",
  login_url: "",
  use_https: false,
  port: String(DEFAULT_PUBLIC_PORT),
  robots: [],
  agent_ids: [PLATFORM],
  qr_relay_id: "",
  phishing_page_id: "",
});

export default function ProjectListPage() {
  const { t } = useI18n();
  const isAdmin = isAdminRole(useAuthStore((s) => s.user)?.role);
  const [projects, setProjects] = useState<ProjectRow[]>([]);
  const [robots, setRobots] = useState<Robot[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [qrRelays, setQrRelays] = useState<QrRelayOption[]>([]);
  const [pageBuilderPages, setPageBuilderPages] = useState<PageBuilderOption[]>([]);
  const [runtimeEnv, setRuntimeEnv] = useState<RuntimeEnvReport | null>(null);
  const [envLoading, setEnvLoading] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [toast, setToast] = useState<{ type: "ok" | "err" | "info"; text: string } | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [modalMode, setModalMode] = useState<"create" | "edit">("create");
  const [editingId, setEditingId] = useState<number | null>(null);
  const [form, setForm] = useState<FormState>(emptyForm);
  const [certFile, setCertFile] = useState<File | null>(null);
  const [keyFile, setKeyFile] = useState<File | null>(null);
  const [existingSSL, setExistingSSL] = useState(false);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<ProjectRow | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [startingId, setStartingId] = useState<number | null>(null);
  const [stoppingId, setStoppingId] = useState<number | null>(null);
  const [buildingId, setBuildingId] = useState<number | null>(null);
  const buildPollRef = useRef<number | null>(null);

  const anyTask =
    startingId !== null || stoppingId !== null || buildingId !== null;

  const showToast = useCallback((type: "ok" | "err" | "info", text: string) => {
    setToast({ type, text });
    window.setTimeout(() => setToast(null), 4000);
  }, []);

  const fetchProjects = useCallback(async () => {
    setLoading(true);
    try {
      const { data } = await api.getProjects();
      setProjects(Array.isArray(data) ? data : []);
    } catch {
      showToast("err", t("project.fetchListFailed"));
    } finally {
      setLoading(false);
    }
  }, [showToast, t]);

  const clearBuildPoll = useCallback(() => {
    if (buildPollRef.current !== null) {
      window.clearInterval(buildPollRef.current);
      buildPollRef.current = null;
    }
  }, []);

  const pollBuild = useCallback(
    (projectID: number, projectName: string) => {
      clearBuildPoll();
      buildPollRef.current = window.setInterval(async () => {
        try {
          const { data } = await api.getBuildStatus(projectID);
          const status = String(data?.status || "").toLowerCase();
          if (status !== "success" && status !== "failed") return;
          clearBuildPoll();
          setBuildingId(null);
          await fetchProjects();
          if (status === "success") {
            showToast(
              "ok",
              t("project.buildCompleted", {
                name: projectName,
                action: t("project.buildDockerLabel"),
              }),
            );
          } else {
            showToast("err", t("project.buildFailed", { name: projectName }));
          }
        } catch {
          /* keep polling while the build endpoint is transiently unavailable */
        }
      }, 1000);
    },
    [clearBuildPoll, fetchProjects, showToast, t],
  );

  const fetchRobots = useCallback(async () => {
    try {
      const { data } = await api.getRobots();
      setRobots(Array.isArray(data) ? data : []);
    } catch {
      showToast("err", t("project.fetchRobotsFailed"));
    }
  }, [showToast, t]);

  const fetchAgents = useCallback(async () => {
    try {
      const { data } = await api.getAgents();
      setAgents(Array.isArray(data) ? data : []);
    } catch {
      showToast("err", t("project.fetchAgentsFailed"));
    }
  }, [showToast, t]);

  const fetchQrRelays = useCallback(async () => {
    try {
      const { data } = await api.getQrRelays();
      setQrRelays(Array.isArray(data) ? (data as QrRelayOption[]) : []);
    } catch {
      showToast("err", t("project.qrRelayFetchFailed"));
    }
  }, [showToast, t]);

  const fetchPageBuilderPages = useCallback(async () => {
    try {
      const { data } = await api.getPhishingPages();
      setPageBuilderPages(Array.isArray(data) ? (data as PageBuilderOption[]) : []);
    } catch {
      showToast("err", t("project.pageBuilderFetchFailed"));
    }
  }, [showToast, t]);

  const fetchRuntimeEnv = useCallback(async (refresh = false) => {
    setEnvLoading(true);
    try {
      const { data } = await api.getEnvironmentCheck(refresh);
      if (data?.docker && data?.flask) {
        setRuntimeEnv(data as RuntimeEnvReport);
      }
    } catch {
      /* non-blocking status bar */
    } finally {
      setEnvLoading(false);
    }
  }, []);

  const copyCommand = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey((curr) => (curr === key ? null : curr)), 1600);
    } catch {
      /* clipboard may be unavailable on non-HTTPS origins */
    }
  };

  useEffect(() => {
    fetchProjects();
    fetchRobots();
    fetchAgents();
    fetchQrRelays();
    fetchPageBuilderPages();
    void fetchRuntimeEnv(false);
  }, [fetchProjects, fetchRobots, fetchAgents, fetchQrRelays, fetchPageBuilderPages, fetchRuntimeEnv]);

  useEffect(() => () => clearBuildPoll(), [clearBuildPoll]);

  // Resume polling after a page refresh if a build is already running.
  useEffect(() => {
    if (buildingId !== null) return;
    const building = projects.find(
      (project) => String(project.build_status || "").toLowerCase() === "building",
    );
    if (!building) return;
    setBuildingId(building.id);
    pollBuild(building.id, building.name);
  }, [projects, buildingId, pollBuild]);

  const accessUrl = (record: ProjectRow) =>
    buildAccessUrl(record, typeof window !== "undefined" ? window.location.hostname : "localhost");

  const openCreate = () => {
    setModalMode("create");
    setEditingId(null);
    setForm(emptyForm());
    setCertFile(null);
    setKeyFile(null);
    setExistingSSL(false);
    setFormError("");
    setModalOpen(true);
  };

  const openEdit = (record: ProjectRow) => {
    setModalMode("edit");
    setEditingId(record.id);
    setForm({
      name: record.name || "",
      run_mode: projectRunMode(record) as "docker" | "local",
      frontend_route: record.frontend_route || "",
      login_url: record.login_url || "",
      use_https: !!record.use_https,
      port: String(record.port || DEFAULT_PUBLIC_PORT),
      robots: record.robot_ids || [],
      agent_ids: record.agent_ids?.length ? record.agent_ids : [PLATFORM],
      qr_relay_id: record.qr_relay_id ? String(record.qr_relay_id) : "",
      phishing_page_id: "",
    });
    setCertFile(null);
    setKeyFile(null);
    setExistingSSL(!!record.has_ssl_cert);
    setFormError("");
    setModalOpen(true);
  };

  const onAgentIdsChange = (vals: string[]) => {
    const prev = form.agent_ids.map(String);
    const added = vals.filter((v) => !prev.includes(v));
    let next = vals;
    if (added.includes(PLATFORM)) {
      next = [PLATFORM];
    } else {
      next = vals.filter((v) => v !== PLATFORM);
    }
    if (next.length === 0) next = [PLATFORM];
    setForm({
      ...form,
      agent_ids: next.map((v) => (v === PLATFORM ? PLATFORM : Number(v))),
    });
  };

  const validateForm = () => {
    if (!form.name.trim()) return t("project.nameRequired");
    if (!NAME_RE.test(form.name)) return t("project.namePattern");
    if (!form.run_mode) return t("project.runModeRequired");
    if (!form.frontend_route.trim()) return t("project.frontendRouteRequired");
    if (!form.login_url.trim()) return t("project.originUrlRequired");
    const portErr = validatePublicPort(form.port);
    if (portErr === "required") return t("project.servicePortRequired");
    if (portErr === "range") return t("project.servicePortRange");
    if (portErr === "unsafe") {
      return t("project.servicePortUnsafe", { port: form.port.trim() });
    }
    if (modalMode === "create" && !form.phishing_page_id) {
      return t("project.htmlPageRequired");
    }
    if (!form.robots.length) return t("project.pushChannelsRequired");
    if (!form.agent_ids.length) return t("project.deployAgentsRequired");
    if (form.use_https) {
      const hasAny = !!certFile || !!keyFile;
      const hasBoth = !!certFile && !!keyFile;
      if (hasAny && !hasBoth) return t("project.sslNeedPair");
      if (!existingSSL && !hasBoth) return t("project.sslRequired");
    }
    return "";
  };

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const err = validateForm();
    if (err) {
      setFormError(err);
      return;
    }
    setSaving(true);
    setFormError("");
    try {
      const fd = new FormData();
      fd.append("name", form.name);
      fd.append("run_mode", form.run_mode);
      fd.append("frontend_route", form.frontend_route);
      fd.append("login_url", form.login_url);
      fd.append("use_https", String(form.use_https));
      fd.append("port", form.port.trim());
      fd.append("robots", JSON.stringify(form.robots));
      const agentIds = form.agent_ids.filter((id) => id !== PLATFORM);
      fd.append("agent_ids", JSON.stringify(agentIds));
      fd.append("qr_relay_id", form.qr_relay_id || "");
      if (form.phishing_page_id) {
        fd.append("phishing_page_id", form.phishing_page_id);
      }
      if (form.use_https && certFile) fd.append("ssl_cert_file", certFile);
      if (form.use_https && keyFile) fd.append("ssl_key_file", keyFile);

      if (editingId) {
        await api.updateProject(editingId, fd);
        showToast("ok", t("project.updateSuccess"));
      } else {
        await api.createProject(fd);
        showToast("ok", t("project.createSuccess"));
      }
      setModalOpen(false);
      fetchProjects();
    } catch (error) {
      setFormError(extractError(error, t("common.operationFailed")));
    } finally {
      setSaving(false);
    }
  };

  const handleToggleStatus = async (record: ProjectRow) => {
    const mode = projectRunMode(record);
    const runtimeStatus = getProjectRuntimeStatus(record);
    const isStopping =
      runtimeStatus === "running" ||
      runtimeStatus === "starting" ||
      runtimeStatus === "stopping";

    if (isStopping) {
      setStoppingId(record.id);
      try {
        const res =
          isLocalProject(record)
            ? await api.stopLocalProject(record.id)
            : await api.stopProject(record.id);
        const status = res.data?.status;
        if (status === "stopping") {
          await fetchProjects();
          const check = window.setInterval(async () => {
            try {
              const { data } = await api.getProject(record.id);
              if (data.container_status === "stopped") {
                window.clearInterval(check);
                showToast("ok", t("project.stopSucceeded"));
                await fetchProjects();
                setStoppingId(null);
              }
            } catch {
              /* keep polling */
            }
          }, 2000);
          window.setTimeout(async () => {
            window.clearInterval(check);
            await fetchProjects();
            setStoppingId(null);
          }, 30000);
          return;
        }
        if (status === "stopped") {
          showToast("ok", t("project.stopActionSucceeded"));
        } else if (status === "already_stopped") {
          showToast("info", t("project.alreadyStopped"));
        } else {
          showToast("info", res.data?.msg || t("common.operationUnknown"));
        }
        await fetchProjects();
        setStoppingId(null);
      } catch (error) {
        const ax = error as { response?: { status?: number }; code?: string };
        if (ax.response?.status === 500 || ax.code === "NETWORK_ERROR") {
          showToast("info", t("project.stopInProgress"));
        } else {
          showToast("err", extractError(error, t("common.operationFailed")));
        }
        setStoppingId(null);
      }
      return;
    }

    setStartingId(record.id);
    try {
      const res =
        mode === "local"
          ? await api.startLocalProject(record.id)
          : await api.startProject(record.id);
      if (res.data?.status === "started") {
        showToast(
          "ok",
          mode === "local"
            ? t("project.startLocalSuccess")
            : t("project.startDockerSuccess"),
        );
      } else {
        showToast("info", res.data?.msg || t("common.operationUnknown"));
      }
    } catch (error) {
      const ax = error as { response?: { status?: number } };
      if (ax.response?.status === 500) {
        showToast("info", t("project.actionMayCompleted"));
      } else {
        showToast("err", extractError(error, t("common.operationFailed")));
      }
    } finally {
      await fetchProjects();
      setStartingId(null);
    }
  };

  const handleBuild = async (record: ProjectRow) => {
    setBuildingId(record.id);
    setProjects((current) =>
      current.map((project) =>
        project.id === record.id
          ? { ...project, build_status: "building" }
          : project,
      ),
    );

    try {
      await api.buildProject(record.id);
    } catch (error) {
      const ax = error as { response?: { status?: number } };
      if (ax.response?.status !== 409) {
        setBuildingId(null);
        showToast("err", extractError(error, t("project.buildFailedSimple")));
        await fetchProjects();
        return;
      }
    }

    pollBuild(record.id, record.name);
  };

  const handlePrimaryAction = (record: ProjectRow) => {
    const action = getProjectPrimaryAction(record);
    if (action === "build" || action === "rebuild") {
      void handleBuild(record);
      return;
    }
    void handleToggleStatus(record);
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const res = await api.deleteProject(deleteTarget.id);
      showToast(
        "ok",
        res.status === 202
          ? t("project.remoteDeleteQueued")
          : t("project.deleteSuccess"),
      );
      setDeleteTarget(null);
      fetchProjects();
    } catch (error) {
      const ax = error as { response?: { status?: number } };
      if (ax.response?.status === 500) {
        showToast("info", t("project.deleteMaybeDone"));
        window.setTimeout(fetchProjects, 1000);
        setDeleteTarget(null);
      } else {
        showToast("err", extractError(error, t("project.deleteFailed")));
      }
    } finally {
      setDeleting(false);
    }
  };

  const runActionText = (record: ProjectRow) => {
    switch (getProjectPrimaryAction(record)) {
      case "manage":
        return t("project.manageRuntime");
      case "stop":
        return t("project.stop");
      case "building":
        return t("project.building");
      case "build":
        return t("project.buildImage");
      case "rebuild":
        return t("project.retryBuild");
      case "start-local":
        return t("project.startLocal");
      case "start-container":
      default:
        return t("project.startContainer");
    }
  };

  const runDisabled = (record: ProjectRow) => {
    if (isAgentHosted(record)) return false;
    return getProjectPrimaryAction(record) === "building";
  };

  const statusBadge = (record: ProjectRow) => {
    const runtimeStatus = getProjectRuntimeStatus(record);
    if (runtimeStatus === "stopping") {
      return <Badge variant="warning">{t("project.stopping")}</Badge>;
    }
    if (runtimeStatus === "starting") {
      return <Badge variant="warning">{t("project.starting")}</Badge>;
    }
    if (runtimeStatus === "running") {
      return (
        <Badge variant="success">
          {isAgentHosted(record)
            ? t("project.agentRunning")
            : isLocalProject(record)
              ? t("project.localRunning")
              : t("project.containerRunning")}
        </Badge>
      );
    }
    return <Badge variant="danger">{t("project.stopped")}</Badge>;
  };

  const runModeBadge = (record: ProjectRow) => {
    if (isAgentHosted(record)) {
      return <Badge variant="secondary">Agent</Badge>;
    }
    return (
      <Badge
        variant={
          projectRunMode(record) === "local" ? "secondary" : "outline"
        }
      >
        {projectRunMode(record) === "local"
          ? t("project.localFlask")
          : t("project.docker")}
      </Badge>
    );
  };

  const modalTitle = useMemo(
    () =>
      t(modalMode === "edit" ? "project.editProject" : "project.newProject"),
    [modalMode, t],
  );

  return (
    <div className="space-y-4 p-4 md:p-6">
      {toast ? (
        <div
          className={`rounded-md border px-3 py-2 text-sm ${
            toast.type === "ok"
              ? "border-emerald-200 bg-emerald-50 text-emerald-800"
              : toast.type === "err"
                ? "border-red-200 bg-red-50 text-red-700"
                : "border-amber-200 bg-amber-50 text-amber-800"
          }`}
        >
          {toast.text}
        </div>
      ) : null}

      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h1 className="text-xl font-semibold">{t("nav.projects")}</h1>
          <p className="text-sm text-slate-500">{t("project.subtitle")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Popover>
            <PopoverTrigger asChild>
              <Button
                type="button"
                variant="outline"
                className="h-9 gap-2.5 px-3 text-xs font-medium text-muted-foreground hover:text-foreground"
                title={t("project.envTitle")}
              >
                <span className="inline-flex items-center gap-1.5">
                  <span
                    className={cn(
                      "h-2 w-2 rounded-full",
                      !runtimeEnv
                        ? "bg-muted-foreground/40"
                        : runtimeEnv.docker.ok
                          ? "bg-emerald-500"
                          : "bg-red-500",
                    )}
                  />
                  Docker
                </span>
                <span aria-hidden className="h-3 w-px bg-border" />
                <span className="inline-flex items-center gap-1.5">
                  <span
                    className={cn(
                      "h-2 w-2 rounded-full",
                      !runtimeEnv
                        ? "bg-muted-foreground/40"
                        : runtimeEnv.flask.ok
                          ? "bg-emerald-500"
                          : "bg-red-500",
                    )}
                  />
                  Flask
                </span>
              </Button>
            </PopoverTrigger>
            <PopoverContent align="end" className="w-80 p-3">
              <div className="mb-2.5 flex items-center justify-between">
                <span className="text-xs font-semibold text-foreground">
                  {t("project.envTitle")}
                </span>
                <button
                  type="button"
                  disabled={envLoading}
                  onClick={() => void fetchRuntimeEnv(true)}
                  className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50"
                  title={t("common.refresh")}
                >
                  <RefreshCw className={cn("h-3 w-3", envLoading && "animate-spin")} />
                  {t("common.refresh")}
                </button>
              </div>
              <div className="space-y-2.5">
                {(
                  [
                    {
                      key: "docker",
                      label: t("project.envDockerDaemon"),
                      icon: Box,
                      item: runtimeEnv?.docker,
                    },
                    {
                      key: "flask",
                      label: t("project.envFlaskRuntime"),
                      icon: Terminal,
                      item: runtimeEnv?.flask,
                    },
                  ] as const
                ).map(({ key, label, icon: Icon, item }) => (
                  <div
                    key={key}
                    className="rounded-md border border-border/80 bg-muted/30 p-2.5 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
                        <Icon className="h-3.5 w-3.5 text-muted-foreground" />
                        {label}
                      </span>
                      {item ? (
                        <Badge
                          variant={item.ok ? "success" : "danger"}
                          className="h-4 gap-1 px-1.5 text-[10px]"
                        >
                          {item.ok ? (
                            <CheckCircle2 className="h-2.5 w-2.5" />
                          ) : (
                            <XCircle className="h-2.5 w-2.5" />
                          )}
                          {item.ok
                            ? t("project.envReady")
                            : t("project.envUnavailable")}
                        </Badge>
                      ) : (
                        <Badge variant="secondary" className="h-4 px-1.5 text-[10px]">
                          {t("project.envChecking")}
                        </Badge>
                      )}
                    </div>
                    {item ? (
                      <div className="mt-1 space-y-1">
                        <p className="text-[11px] text-muted-foreground">{item.summary}</p>
                        {item.detail ? (
                          <p className="break-all font-mono text-[10px] text-muted-foreground/80">
                            {item.detail}
                          </p>
                        ) : null}
                        {!item.ok && item.suggestion ? (
                          <div className="mt-1 flex items-center justify-between gap-1.5 rounded bg-background px-2 py-1 ring-1 ring-border/70">
                            <span className="min-w-0 break-all font-mono text-[10px] text-foreground/85">
                              {item.suggestion}
                            </span>
                            <button
                              type="button"
                              onClick={() => void copyCommand(key, item.suggestion!)}
                              className="shrink-0 rounded p-0.5 text-muted-foreground hover:text-foreground"
                              title="Copy"
                            >
                              {copiedKey === key ? (
                                <Check className="h-3 w-3 text-emerald-600" />
                              ) : (
                                <Copy className="h-3 w-3" />
                              )}
                            </button>
                          </div>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
            </PopoverContent>
          </Popover>
          <Button onClick={openCreate}>
            <Plus className="h-4 w-4" />
            {t("project.newProject")}
          </Button>
        </div>
      </div>

      <Card>
        <CardContent className="p-0 overflow-x-auto">
          <table className="w-full min-w-[900px] text-left text-sm">
            <thead className="border-b bg-slate-50 text-slate-600">
              <tr>
                <th className="px-4 py-3 font-medium">{t("project.projectName")}</th>
                <th className="px-4 py-3 font-medium">{t("project.accessUrl")}</th>
                <th className="px-4 py-3 font-medium">{t("project.runMode")}</th>
                <th className="px-4 py-3 font-medium">{t("project.status")}</th>
                <th className="px-4 py-3 font-medium">{t("common.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {loading ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-slate-500">
                    …
                  </td>
                </tr>
              ) : projects.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-slate-500">
                    {t("common.noData")}
                  </td>
                </tr>
              ) : (
                projects.map((record) => (
                  <tr key={record.id} className="border-b last:border-0">
                    <td className="px-4 py-3 font-medium">{record.name}</td>
                    <td className="px-4 py-3">
                      <a
                        className="break-all text-foreground underline decoration-muted-foreground underline-offset-2 hover:decoration-foreground"
                        href={accessUrl(record)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {accessUrl(record)}
                      </a>
                    </td>
                    <td className="px-4 py-3">{runModeBadge(record)}</td>
                    <td className="px-4 py-3">{statusBadge(record)}</td>
                    <td className="px-4 py-3">
                      {buildingId === record.id ? (
                        <span className="text-slate-500">{t("project.building")}</span>
                      ) : startingId === record.id ? (
                        <span className="text-slate-500">{t("project.starting")}</span>
                      ) : stoppingId === record.id ? (
                        <span className="text-slate-500">{t("project.stopping")}</span>
                      ) : (
                        <div className="flex flex-wrap gap-1">
                          {isAgentHosted(record) ? (
                            <Button
                              variant="link"
                              size="sm"
                              className="h-auto px-1"
                              asChild
                            >
                              <Link
                                to={`/projects/${record.id}/deployments`}
                              >
                                {runActionText(record)}
                              </Link>
                            </Button>
                          ) : (
                            <Button
                              variant="link"
                              size="sm"
                              className="h-auto px-1"
                              disabled={runDisabled(record) || anyTask}
                              onClick={() => handlePrimaryAction(record)}
                            >
                              {runActionText(record)}
                            </Button>
                          )}
                          <Button
                            variant="link"
                            size="sm"
                            className="h-auto px-1"
                            asChild
                          >
                            <Link to={`/projects/${record.id}`}>
                              {t("common.details")}
                            </Link>
                          </Button>
                          <Button
                            variant="link"
                            size="sm"
                            className="h-auto px-1"
                            onClick={() => openEdit(record)}
                          >
                            {t("common.edit")}
                          </Button>
                          {isAdmin ? (
                            <Button
                              variant="link"
                              size="sm"
                              className="h-auto px-1 text-red-600"
                              onClick={() => setDeleteTarget(record)}
                            >
                              {t("common.delete")}
                            </Button>
                          ) : null}
                        </div>
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </CardContent>
      </Card>

      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{modalTitle}</DialogTitle>
          </DialogHeader>
          <form className="space-y-3 [&_input]:h-9 [&_input]:text-sm" onSubmit={onSubmit}>
            <div className="grid w-full grid-cols-[8.5rem_minmax(0,1fr)] items-start gap-x-4 gap-y-3.5">
              <Label
                htmlFor="name"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.projectName")}
              </Label>
              <Input
                id="name"
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder={t("project.namePlaceholder")}
              />

              <Label className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none">
                {t("project.runMode")}
              </Label>
              <div className="space-y-1.5">
                <div className="flex min-h-9 flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant={form.run_mode === "docker" ? "default" : "outline"}
                    className="gap-1.5"
                    onClick={() => setForm({ ...form, run_mode: "docker" })}
                  >
                    {runtimeEnv ? (
                      <span
                        className={cn(
                          "h-1.5 w-1.5 rounded-full",
                          runtimeEnv.docker.ok ? "bg-emerald-400" : "bg-red-400",
                        )}
                      />
                    ) : null}
                    Docker
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant={form.run_mode === "local" ? "default" : "outline"}
                    className="gap-1.5"
                    onClick={() => setForm({ ...form, run_mode: "local" })}
                  >
                    {runtimeEnv ? (
                      <span
                        className={cn(
                          "h-1.5 w-1.5 rounded-full",
                          runtimeEnv.flask.ok ? "bg-emerald-400" : "bg-red-400",
                        )}
                      />
                    ) : null}
                    {t("project.localFlask")}
                  </Button>
                  <span className="text-xs text-slate-500">
                    {t("project.runModeHelp")}
                  </span>
                </div>
                {runtimeEnv && form.run_mode === "docker" && !runtimeEnv.docker.ok ? (
                  <p className="text-xs text-amber-600 dark:text-amber-400">
                    {t("project.envDockerModeHint")}
                  </p>
                ) : null}
                {runtimeEnv && form.run_mode === "local" && !runtimeEnv.flask.ok ? (
                  <p className="text-xs text-amber-600 dark:text-amber-400">
                    {t("project.envLocalModeHint")}
                    {runtimeEnv.flask.suggestion ? ` (${runtimeEnv.flask.suggestion})` : ""}
                  </p>
                ) : null}
              </div>

              <Label
                htmlFor="frontend_route"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.frontendRoute")}
              </Label>
              <Input
                id="frontend_route"
                value={form.frontend_route}
                onChange={(e) =>
                  setForm({ ...form, frontend_route: e.target.value })
                }
                placeholder={t("project.frontendRoutePlaceholder")}
              />

              <Label
                htmlFor="login_url"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.originUrl")}
              </Label>
              <Input
                id="login_url"
                value={form.login_url}
                onChange={(e) =>
                  setForm({ ...form, login_url: e.target.value })
                }
                placeholder={t("project.originUrlPlaceholder")}
              />

              <Label
                htmlFor="qr_relay_id"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.qrRelay")}
              </Label>
              <div className="space-y-1">
                <NativeSelect
                  id="qr_relay_id"
                  value={form.qr_relay_id}
                  onChange={(e) =>
                    setForm({ ...form, qr_relay_id: e.target.value })
                  }
                >
                  <option value="">{t("project.qrRelayNone")}</option>
                  {qrRelays.map((relay) => (
                    <option key={relay.id} value={String(relay.id)}>
                      {relay.name}
                      {relay.enabled === false ? " (paused)" : ""}
                    </option>
                  ))}
                </NativeSelect>
                <p className="text-xs text-slate-500">{t("project.qrRelayHint")}</p>
              </div>

              <Label
                htmlFor="port"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {form.run_mode === "local"
                  ? t("project.localPort")
                  : t("project.mappedPort")}
              </Label>
              <div className="space-y-1">
                <Input
                  id="port"
                  type="number"
                  min={MIN_PUBLIC_PORT}
                  max={MAX_PUBLIC_PORT}
                  className="w-32"
                  value={form.port}
                  onChange={(e) =>
                    setForm({ ...form, port: e.target.value })
                  }
                  placeholder={
                    form.run_mode === "local"
                      ? t("project.localPortPlaceholder")
                      : t("project.mappedPortPlaceholder")
                  }
                />
                <p className="text-xs text-slate-500">
                  {form.run_mode === "local"
                    ? t("project.localPortTip")
                    : t("project.mappedPortTip")}
                </p>
              </div>

              <Label
                htmlFor="phishing_page_id"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.pageBuilderPage")}
              </Label>
              <div className="space-y-1">
                <NativeSelect
                  id="phishing_page_id"
                  value={form.phishing_page_id}
                  onChange={(e) => {
                    const phishing_page_id = e.target.value;
                    const page = pageBuilderPages.find(
                      (item) => String(item.id) === phishing_page_id,
                    );
                    setForm({
                      ...form,
                      phishing_page_id,
                      login_url: page?.url?.trim() || form.login_url,
                    });
                  }}
                >
                  <option value="">
                    {modalMode === "edit"
                      ? t("project.pageBuilderKeepCurrent")
                      : t("project.pageBuilderSelect")}
                  </option>
                  {pageBuilderPages.map((page) => (
                    <option key={page.id} value={String(page.id)}>
                      {page.name}
                    </option>
                  ))}
                </NativeSelect>
                <p className="text-xs text-slate-500">
                  {pageBuilderPages.length === 0 ? (
                    <>
                      {t("project.pageBuilderEmpty")}{" "}
                      <Link
                        to="/workbench/page-builder"
                        className="underline underline-offset-2"
                      >
                        {t("nav.pageBuilder")}
                      </Link>
                    </>
                  ) : (
                    t("project.pageBuilderHint")
                  )}
                </p>
              </div>

              <Label className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none">
                {t("project.pushChannels")}
              </Label>
              <MultiSelect
                options={robots.map((robot) => ({
                  value: String(robot.id),
                  label: robot.name,
                }))}
                value={form.robots.map(String)}
                onChange={(vals) =>
                  setForm({
                    ...form,
                    robots: vals.map((v) => Number(v)).filter((n) => !Number.isNaN(n)),
                  })
                }
                placeholder={t("project.pushChannelsPlaceholder")}
                emptyText={t("common.noData")}
              />

              <Label className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none">
                {t("project.deployAgents")}
              </Label>
              <div className="space-y-1">
                <MultiSelect
                  options={[
                    {
                      value: PLATFORM,
                      label: t("project.deployOnPlatform"),
                    },
                    ...agents.map((agent) => ({
                      value: String(agent.id),
                      label: `${agent.name} · ${agent.hostname || agent.agent_id} · ${
                        agent.status === "online"
                          ? t("agent.online")
                          : t("agent.offline")
                      }`,
                      disabled: agent.status !== "online",
                    })),
                  ]}
                  value={form.agent_ids.map(String)}
                  onChange={onAgentIdsChange}
                  placeholder={t("project.deployAgentsPlaceholder")}
                  emptyText={t("common.noData")}
                />
                <p className="text-xs text-slate-500">
                  {form.agent_ids.includes(PLATFORM)
                    ? t("project.deployOnPlatformTip")
                    : t("project.deployAgentsTip")}
                </p>
              </div>

              <Label
                htmlFor="use_https"
                className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none"
              >
                {t("project.enableSSL")}
              </Label>
              <div className="flex h-9 items-center">
                <Switch
                  id="use_https"
                  checked={form.use_https}
                  onCheckedChange={(use_https) => {
                    setForm({ ...form, use_https });
                    if (!use_https) {
                      setCertFile(null);
                      setKeyFile(null);
                    }
                  }}
                />
              </div>
            </div>

            {form.use_https ? (
              <div className="grid w-full grid-cols-[8.5rem_minmax(0,1fr)] items-start gap-x-4 gap-y-3.5 rounded-md border bg-slate-50 p-3">
                <Label className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none">
                  {t("project.uploadCert")}
                </Label>
                <FileUpload
                  id="ssl_cert"
                  accept=".pem,.crt,.cer"
                  value={certFile}
                  onChange={setCertFile}
                  buttonLabel={t("project.uploadCert")}
                />
                <Label className="flex h-9 items-center justify-end whitespace-nowrap text-right text-sm leading-none">
                  {t("project.uploadKey")}
                </Label>
                <div className="space-y-1">
                  <FileUpload
                    id="ssl_key"
                    accept=".key,.pem"
                    value={keyFile}
                    onChange={setKeyFile}
                    buttonLabel={t("project.uploadKey")}
                  />
                  <p className="text-xs text-slate-500">{t("project.sslTip")}</p>
                </div>
              </div>
            ) : null}

            {formError ? (
              <p className="text-sm text-red-600">{formError}</p>
            ) : null}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setModalOpen(false)}
                disabled={saving}
              >
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={saving}>
                {saving
                  ? "…"
                  : modalMode === "edit"
                    ? t("common.update")
                    : t("common.create")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("common.deleteConfirmTitle")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("project.deleteConfirm", { name: deleteTarget?.name || "" })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>
              {t("common.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="bg-red-600 hover:bg-red-700"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                confirmDelete();
              }}
            >
              {deleting ? "…" : t("common.confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
