import { useCallback, useEffect, useState } from 'react';
import { parseHostUpdateApplyResult, parseHostUpdateCheck } from '../../lib/parsers';
import type { HostUpdateApplyResult, HostUpdateCheck, LocalHostLogsResponse } from '../../lib/types';
import type { LocalHostStatus, ModexWSClient } from '../../lib/wsClient';
import {
  fmtBytes,
  type CleanupReport,
  type DoctorReport,
  type StorageStatusReport,
} from './SettingsControls';

export interface UseHostDiagnosticsDeps {
  open: boolean;
  active: boolean;
  activeHostId: string;
  client: ModexWSClient | null;
  onToast: (msg: string, isError?: boolean) => void;
}

export function useHostDiagnostics({
  open,
  active,
  activeHostId,
  client,
  onToast,
}: UseHostDiagnosticsDeps) {
  const [doctor, setDoctor] = useState<DoctorReport | null>(null);
  const [loadingDoctor, setLoadingDoctor] = useState(false);
  const [storage, setStorage] = useState<StorageStatusReport | null>(null);
  const [loadingStorage, setLoadingStorage] = useState(false);
  const [cleanupPreview, setCleanupPreview] = useState<CleanupReport | null>(null);
  const [confirmCleanup, setConfirmCleanup] = useState(false);
  const [cleaning, setCleaning] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<HostUpdateCheck | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [confirmUpdateApply, setConfirmUpdateApply] = useState(false);
  const [applyingUpdate, setApplyingUpdate] = useState(false);
  const [applyResult, setApplyResult] = useState<HostUpdateApplyResult | null>(null);
  const [localHostStatus, setLocalHostStatus] = useState<LocalHostStatus | null>(null);
  const [loadingLocalHost, setLoadingLocalHost] = useState(false);
  const [localHostBusy, setLocalHostBusy] = useState<'start' | 'stop' | 'restart' | ''>('');
  const [confirmLocalHostAction, setConfirmLocalHostAction] = useState<'stop' | 'restart' | null>(null);
  const [localHostLogs, setLocalHostLogs] = useState<LocalHostLogsResponse | null>(null);
  const [logsOpen, setLogsOpen] = useState(false);
  const [loadingLogs, setLoadingLogs] = useState(false);

  const loadLocalHostStatus = useCallback(async () => {
    if (!client || activeHostId !== 'local') return;
    setLoadingLocalHost(true);
    try {
      const st = await client.getLocalHostStatus();
      setLocalHostStatus(st);
    } catch {
      // Ignore transient status fetch failures
    } finally {
      setLoadingLocalHost(false);
    }
  }, [activeHostId, client]);

  const loadLocalHostLogs = useCallback(async () => {
    if (!client || activeHostId !== 'local') return;
    setLoadingLogs(true);
    try {
      const res = await client.getLocalHostLogs(120);
      setLocalHostLogs(res);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed loading local host logs', true);
    } finally {
      setLoadingLogs(false);
    }
  }, [activeHostId, client, onToast]);

  const toggleLogs = useCallback(() => {
    setLogsOpen((prev) => {
      const next = !prev;
      if (next) void loadLocalHostLogs();
      return next;
    });
  }, [loadLocalHostLogs]);

  const runLocalHostAction = useCallback(
    async (action: 'start' | 'stop' | 'restart') => {
      if (!client || activeHostId !== 'local' || localHostBusy) return;
      setLocalHostBusy(action);
      try {
        if (action === 'start') {
          const res = await client.startLocalHost();
          setLocalHostStatus(res.status);
        } else if (action === 'stop') {
          const res = await client.stopLocalHost();
          setLocalHostStatus(res.status);
        } else {
          const res = await client.restartLocalHost();
          setLocalHostStatus(res.status);
        }
        setConfirmLocalHostAction(null);
      } catch (err) {
        onToast(err instanceof Error ? err.message : `Local host ${action} failed`, true);
      } finally {
        setLocalHostBusy('');
      }
    },
    [activeHostId, client, localHostBusy, onToast],
  );

  const loadStorage = useCallback(async () => {
    if (!client) return;
    setLoadingStorage(true);
    try {
      const res = await client.call<StorageStatusReport>('storage/status', {});
      setStorage(res);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed loading host storage status', true);
    } finally {
      setLoadingStorage(false);
    }
  }, [client, onToast]);

  useEffect(() => {
    setDoctor(null);
    setLoadingDoctor(false);
    setStorage(null);
    setLoadingStorage(false);
    setCleanupPreview(null);
    setConfirmCleanup(false);
    setCleaning(false);
    setUpdateInfo(null);
    setCheckingUpdate(false);
    setConfirmUpdateApply(false);
    setApplyingUpdate(false);
    setApplyResult(null);
    setLocalHostStatus(null);
    setLoadingLocalHost(false);
    setLocalHostBusy('');
    setConfirmLocalHostAction(null);
    setLocalHostLogs(null);
    setLogsOpen(false);
    setLoadingLogs(false);
  }, [activeHostId]);

  useEffect(() => {
    if (!open) {
      setConfirmCleanup(false);
      setConfirmUpdateApply(false);
      setConfirmLocalHostAction(null);
    }
  }, [open]);

  useEffect(() => {
    if (open && active && !storage) {
      void loadStorage();
    }
    if (open && active && activeHostId === 'local' && !localHostStatus) {
      void loadLocalHostStatus();
    }
  }, [active, activeHostId, loadLocalHostStatus, loadStorage, localHostStatus, open, storage]);

  const runDoctor = useCallback(async () => {
    if (!client) return;
    setLoadingDoctor(true);
    try {
      const rep = await client.call<DoctorReport>('host/doctor', {});
      setDoctor(rep);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host doctor failed', true);
    } finally {
      setLoadingDoctor(false);
    }
  }, [client, onToast]);

  const runCleanup = useCallback(
    async (dryRun: boolean) => {
      if (!client) return;
      setCleaning(true);
      try {
        const params = dryRun
          ? { dry_run: true, prune_orphan_checkpoints: true }
          : { dry_run: false, prune_orphan_checkpoints: true, run_checkpoint_gc: true };
        const res = await client.call<CleanupReport>('storage/cleanup', params);
        setCleanupPreview(res);
        if (!dryRun) {
          setConfirmCleanup(false);
          await loadStorage();
          onToast(`Freed ${fmtBytes(res.total_bytes_freed)}`);
        }
      } catch (err) {
        onToast(err instanceof Error ? err.message : 'Storage cleanup failed', true);
      } finally {
        setCleaning(false);
      }
    },
    [client, loadStorage, onToast],
  );

  const checkUpdates = useCallback(async () => {
    if (!client) return;
    setCheckingUpdate(true);
    try {
      const res = await client.call('host/update/check', {});
      setUpdateInfo(parseHostUpdateCheck(res));
      setApplyResult(null);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Update check failed', true);
    } finally {
      setCheckingUpdate(false);
    }
  }, [client, onToast]);

  const applyHostUpdate = useCallback(async () => {
    if (!client || !updateInfo || applyingUpdate) return;
    setApplyingUpdate(true);
    try {
      const params: Record<string, unknown> = { reload: true };
      if (updateInfo.latestVersion) params.version = updateInfo.latestVersion;
      const raw = await client.call('host/update/apply', params, 130_000);
      const res = parseHostUpdateApplyResult(raw);
      setApplyResult(res);
      setConfirmUpdateApply(false);
      onToast(res.reloadNote || (res.updated ? `Updated host to ${res.targetVersion}` : 'Host is already up to date'));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host update apply failed', true);
    } finally {
      setApplyingUpdate(false);
    }
  }, [applyingUpdate, client, onToast, updateInfo]);

  return {
    doctor,
    loadingDoctor,
    storage,
    loadingStorage,
    cleanupPreview,
    confirmCleanup,
    setConfirmCleanup,
    cleaning,
    updateInfo,
    checkingUpdate,
    confirmUpdateApply,
    setConfirmUpdateApply,
    applyingUpdate,
    applyResult,
    localHostStatus,
    loadingLocalHost,
    localHostBusy,
    confirmLocalHostAction,
    setConfirmLocalHostAction,
    localHostLogs,
    logsOpen,
    loadingLogs,
    loadLocalHostStatus,
    loadLocalHostLogs,
    toggleLogs,
    runLocalHostAction,
    loadStorage,
    runDoctor,
    runCleanup,
    checkUpdates,
    applyHostUpdate,
  };
}

export type HostDiagnosticsController = ReturnType<typeof useHostDiagnostics>;
