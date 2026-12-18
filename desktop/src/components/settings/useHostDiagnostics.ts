import { useCallback, useEffect, useState } from 'react';
import { parseHostUpdateApplyResult, parseHostUpdateCheck } from '../../lib/parsers';
import type { HostUpdateApplyResult, HostUpdateCheck } from '../../lib/types';
import type { ModexWSClient } from '../../lib/wsClient';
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
  }, [activeHostId]);

  useEffect(() => {
    if (!open) {
      setConfirmCleanup(false);
      setConfirmUpdateApply(false);
    }
  }, [open]);

  useEffect(() => {
    if (open && active && !storage) {
      void loadStorage();
    }
  }, [active, loadStorage, open, storage]);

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
    setApplyResult(null);
    try {
      const res = await client.call('host/update/check', {});
      setUpdateInfo(parseHostUpdateCheck(res));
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
    loadStorage,
    runDoctor,
    runCleanup,
    checkUpdates,
    applyHostUpdate,
  };
}

export type HostDiagnosticsController = ReturnType<typeof useHostDiagnostics>;
