"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";

import { ShieldBan } from "lucide-react";
import { api } from "@/api";
import { useI18n } from "@/i18n";
import { RECORDS_POLL_INTERVAL_MS } from "@/utils/projectDetailHelpers";
import { isIPBlacklisted, type IPBlacklistEntry } from "@/utils/ipBlacklist";
import { Button } from "@/components/ui/button";
import { RefreshButton } from "@/components/ui/refresh-button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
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
import { useProjectWorkspace } from "./ProjectDetailLayout";

type CredentialEvent = {
  id: number;
  event_id?: string;
  submission_id?: string;
  stage?: string;
  username?: string;
  password?: string;
  captchavalue?: string;
  ip_address?: string;
  ip_location?: string;
  source?: string;
  created_at?: string;
};

type CredentialAccount = {
  id: number;
  username?: string;
  username_key?: string;
  first_seen_at?: string;
  last_seen_at?: string;
  event_count?: number;
  attempt_count?: number;
  latest_ip?: string;
  latest_event?: CredentialEvent;
};

type CredentialAttempt = {
  id: number;
  submission_id?: string;
  started_at?: string;
  last_event_at?: string;
  status?: string;
  ip_address?: string;
};

type HistoryAttempt = CredentialAttempt & { events: CredentialEvent[] };

type BlacklistEntry = IPBlacklistEntry & {
  id: number;
  ip_address: string;
};

export default function ProjectRecords() {
  const { project } = useProjectWorkspace();
  const { id } = useParams();
  const { t, dateLocale } = useI18n();
  const [accounts, setAccounts] = useState<CredentialAccount[]>([]);
  const [loading, setLoading] = useState(false);
  const [keyword, setKeyword] = useState("");
  const [error, setError] = useState("");
  const [toast, setToast] = useState("");
  const [blacklistEntries, setBlacklistEntries] = useState<BlacklistEntry[]>([]);
  const [pendingIp, setPendingIp] = useState<{
    ip: string;
    accountId: number;
  } | null>(null);
  const [blocking, setBlocking] = useState(false);

  const [historyAccount, setHistoryAccount] = useState<CredentialAccount | null>(
    null,
  );
  const [historyAttempts, setHistoryAttempts] = useState<HistoryAttempt[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);

  const loadBlacklist = useCallback(async () => {
    try {
      const { data } = await api.getIPBlacklist();
      const entries = Array.isArray(data) ? (data as BlacklistEntry[]) : [];
      setBlacklistEntries(
        entries.filter((entry) => String(entry.ip_address || "").trim()),
      );
    } catch {
      /* non-fatal for records view */
    }
  }, []);

  const load = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    try {
      const { data } = await api.getCredentialAccounts(id);
      setAccounts(Array.isArray(data) ? data : []);
      setError("");
    } catch {
      setError(t("project.credentialsFetchFailed"));
    } finally {
      setLoading(false);
    }
  }, [id, t]);

  useEffect(() => {
    load();
    loadBlacklist();
    const timer = window.setInterval(load, RECORDS_POLL_INTERVAL_MS);
    return () => window.clearInterval(timer);
  }, [load, loadBlacklist]);

  useEffect(() => {
    if (!toast) return;
    const timer = window.setTimeout(() => setToast(""), 3000);
    return () => window.clearTimeout(timer);
  }, [toast]);

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    if (!q) return accounts;
    return accounts.filter((account) => {
      const values = [
        account.username,
        account.latest_ip,
        account.latest_event?.ip_address,
        account.latest_event?.ip_location,
        account.latest_event?.password,
        account.latest_event?.captchavalue,
      ];
      return values.some((value) =>
        String(value ?? "")
          .toLowerCase()
          .includes(q),
      );
    });
  }, [accounts, keyword]);

  const format = (v?: string) =>
    v ? new Date(v).toLocaleString(dateLocale) : "-";

  const exportCsv = () => {
    if (!filtered.length) {
      setError(t("project.noCredentialsToExport"));
      return;
    }
    const escape = (v: unknown) => `"${String(v ?? "").replace(/"/g, '""')}"`;
    const content = [
      [
        "Account",
        "Attempts",
        "Submissions",
        "First Seen",
        "Last Seen",
        "Latest IP",
        "Latest Password",
        "Latest Captcha",
      ],
      ...filtered.map((account) => [
        account.username,
        account.attempt_count ?? 0,
        account.event_count ?? 0,
        format(account.first_seen_at),
        format(account.last_seen_at),
        account.latest_event?.ip_address || account.latest_ip,
        account.latest_event?.password,
        account.latest_event?.captchavalue,
      ]),
    ]
      .map((row) => row.map(escape).join(","))
      .join("\n");
    const url = URL.createObjectURL(
      new Blob(["\ufeff", content], { type: "text/csv;charset=utf-8" }),
    );
    const a = document.createElement("a");
    a.href = url;
    a.download = `${project.name || "project"}-accounts.csv`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const requestBlacklist = (account: CredentialAccount) => {
    const ip = String(
      account.latest_event?.ip_address || account.latest_ip || "",
    ).trim();
    if (!ip) {
      setError(t("project.noIpToBlacklist"));
      return;
    }
    setPendingIp({ ip, accountId: account.id });
  };

  const confirmBlacklist = async () => {
    if (!pendingIp) return;
    setBlocking(true);
    setError("");
    try {
      await api.createIPBlacklistEntry({
        ip_address: pendingIp.ip,
        reason: t("project.addToBlacklistReason", { id: pendingIp.accountId }),
        enabled: true,
      });
      await loadBlacklist();
      setToast(t("project.addToBlacklistSuccess"));
      setPendingIp(null);
    } catch (err) {
      const ax = err as { response?: { data?: { error?: string } } };
      setError(ax.response?.data?.error || t("project.addToBlacklistFailed"));
      setPendingIp(null);
    } finally {
      setBlocking(false);
    }
  };

  const openHistory = async (account: CredentialAccount) => {
    setHistoryAccount(account);
    setHistoryAttempts([]);
    setHistoryLoading(true);
    try {
      const { data } = await api.getCredentialAccountAttempts(account.id);
      const attempts = Array.isArray(data) ? (data as CredentialAttempt[]) : [];
      const withEvents = await Promise.all(
        attempts.map(async (attempt) => {
          try {
            const events = await api.getCredentialAttemptEvents(attempt.id);
            return {
              ...attempt,
              events: Array.isArray(events.data)
                ? (events.data as CredentialEvent[])
                : [],
            };
          } catch {
            return { ...attempt, events: [] as CredentialEvent[] };
          }
        }),
      );
      setHistoryAttempts(withEvents);
    } catch {
      setError(t("project.credentialsFetchFailed"));
    } finally {
      setHistoryLoading(false);
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
        <div>
          <h2 className="text-lg font-semibold">
            {t("project.workspaceRecords")}
          </h2>
          <p className="text-sm text-slate-500">
            {t("project.credentialsSubtitle")}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <Input
            className="w-64"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder={t("project.searchRecords")}
          />
          <RefreshButton onClick={load} loading={loading} />
          <Button
            variant="outline"
            onClick={exportCsv}
            disabled={!filtered.length}
          >
            {t("project.exportCsv")}
          </Button>
        </div>
      </div>

      {error ? (
        <p className="rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">
          {error}
        </p>
      ) : null}
      {toast ? (
        <p className="rounded-md border border-emerald-200 bg-emerald-50 px-3 py-2 text-sm text-emerald-700">
          {toast}
        </p>
      ) : null}

      <Card>
        <CardContent className="overflow-x-auto p-0">
          <table className="w-full min-w-[980px] text-left text-sm">
            <thead className="border-b bg-slate-50 text-slate-600">
              <tr>
                <th className="px-4 py-3 font-medium">
                  {t("project.tableUsername")}
                </th>
                <th className="px-4 py-3 font-medium">
                  {t("project.tableAttempts")}
                </th>
                <th className="px-4 py-3 font-medium">
                  {t("project.tableEvents")}
                </th>
                <th className="px-4 py-3 font-medium">{t("project.tableTime")}</th>
                <th className="px-4 py-3 font-medium">IP</th>
                <th className="px-4 py-3 font-medium">
                  {t("project.tablePassword")}
                </th>
                <th className="px-4 py-3 font-medium">
                  {t("project.tableCaptcha")}
                </th>
                <th className="px-4 py-3 font-medium">{t("common.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {loading && filtered.length === 0 ? (
                <tr>
                  <td colSpan={8} className="px-4 py-8 text-center text-slate-500">
                    …
                  </td>
                </tr>
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={8} className="px-4 py-8 text-center text-slate-500">
                    {t("project.credentialsEmpty")}
                  </td>
                </tr>
              ) : (
                [...filtered]
                  .sort(
                    (a, b) =>
                      new Date(b.last_seen_at || 0).getTime() -
                      new Date(a.last_seen_at || 0).getTime(),
                  )
                  .map((account) => {
                    const ip = String(
                      account.latest_event?.ip_address || account.latest_ip || "",
                    ).trim();
                    const already = ip
                      ? isIPBlacklisted(ip, blacklistEntries)
                      : false;
                    return (
                      <tr key={account.id} className="border-b last:border-0">
                        <td className="px-4 py-3 font-mono text-xs">
                          {account.username || "-"}
                        </td>
                        <td className="px-4 py-3">{account.attempt_count ?? 0}</td>
                        <td className="px-4 py-3">{account.event_count ?? 0}</td>
                        <td className="px-4 py-3 whitespace-nowrap">
                          {format(account.last_seen_at)}
                        </td>
                        <td className="px-4 py-3 font-mono text-xs">
                          {ip || "-"}
                        </td>
                        <td className="px-4 py-3 font-mono text-xs">
                          {account.latest_event?.password || "-"}
                        </td>
                        <td className="px-4 py-3 font-mono text-xs">
                          {account.latest_event?.captchavalue || "-"}
                        </td>
                        <td className="px-4 py-3">
                          <div className="flex flex-wrap gap-1">
                            <Button
                              variant="link"
                              size="sm"
                              className="h-auto px-1"
                              onClick={() => openHistory(account)}
                            >
                              {t("project.history")}
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={!ip || already || blocking}
                              onClick={() => requestBlacklist(account)}
                              title={
                                already
                                  ? t("project.alreadyBlacklisted")
                                  : t("project.addToBlacklist")
                              }
                            >
                              <ShieldBan className="h-3.5 w-3.5" />
                              {already
                                ? t("project.alreadyBlacklisted")
                                : t("project.addToBlacklist")}
                            </Button>
                          </div>
                        </td>
                      </tr>
                    );
                  })
              )}
            </tbody>
          </table>
        </CardContent>
      </Card>

      {historyAccount ? (
        <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/50 p-4">
          <Card className="my-8 w-full max-w-3xl">
            <CardHeader>
              <CardTitle>
                {historyAccount.username || "-"} · {t("project.history")}
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              {historyLoading ? (
                <p className="text-sm text-slate-500">…</p>
              ) : historyAttempts.length === 0 ? (
                <p className="text-sm text-slate-500">
                  {t("project.historyEmpty")}
                </p>
              ) : (
                historyAttempts.map((attempt) => (
                  <div
                    key={attempt.id}
                    className="rounded-md border p-3 text-sm"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-mono text-xs">
                        {attempt.submission_id || "-"}
                      </span>
                      <span className="text-xs text-slate-500">
                        {format(attempt.started_at)} · {attempt.status || "-"}
                      </span>
                    </div>
                    <table className="mt-2 w-full text-left text-xs">
                      <thead className="text-slate-500">
                        <tr>
                          <th className="py-1">{t("project.tableTime")}</th>
                          <th className="py-1">{t("project.tableUsername")}</th>
                          <th className="py-1">{t("project.tablePassword")}</th>
                          <th className="py-1">{t("project.tableCaptcha")}</th>
                          <th className="py-1">IP</th>
                        </tr>
                      </thead>
                      <tbody>
                        {attempt.events.map((event) => (
                          <tr key={event.id} className="border-t">
                            <td className="py-1 whitespace-nowrap">
                              {format(event.created_at)}
                            </td>
                            <td className="py-1 font-mono">
                              {event.username || "-"}
                            </td>
                            <td className="py-1 font-mono">
                              {event.password || "-"}
                            </td>
                            <td className="py-1 font-mono">
                              {event.captchavalue || "-"}
                            </td>
                            <td className="py-1 font-mono">
                              {event.ip_address || "-"}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ))
              )}
              <div className="flex justify-end">
                <Button
                  variant="outline"
                  onClick={() => {
                    setHistoryAccount(null);
                    setHistoryAttempts([]);
                  }}
                >
                  {t("common.close")}
                </Button>
              </div>
            </CardContent>
          </Card>
        </div>
      ) : null}

      <AlertDialog
        open={!!pendingIp}
        onOpenChange={(open) => {
          if (!open && !blocking) setPendingIp(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("project.addToBlacklist")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("project.addToBlacklistConfirm", {
                ip: pendingIp?.ip || "",
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={blocking}>
              {t("common.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="bg-red-600 hover:bg-red-700"
              disabled={blocking}
              onClick={(e) => {
                e.preventDefault();
                confirmBlacklist();
              }}
            >
              {blocking ? "…" : t("common.confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
