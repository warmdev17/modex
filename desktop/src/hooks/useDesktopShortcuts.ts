import type React from 'react';
import { useEffect } from 'react';
import { eventToKeySpec, matchesKeySpec } from '../lib/keybindings';
import type { DesktopKeybindings } from '../lib/types';

export interface UseDesktopShortcutsDeps {
  keybindings: DesktopKeybindings;
  previewSupported: boolean;
  paletteOpen: boolean;
  globalSearchOpen?: boolean;
  projectModalOpen: boolean;
  orchModalOpen: boolean;
  settingsOpen: boolean;
  takeoverConfirmOpen: boolean;
  lightboxOpen: boolean;
  activeThreadId?: string;
  transcriptSearchOpen?: boolean;
  promptJumpOpen?: boolean;
  activeOrchRunId: string;
  activeTurnId: string;
  pendingTurn: boolean;
  cycleModeListLength: number;
  cycleMode: () => void;
  setPaletteOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setPreviewOpen: React.Dispatch<React.SetStateAction<boolean>>;
  onOpenTranscriptSearch?: () => void;
  onCloseTranscriptSearch?: () => void;
  onOpenGlobalSearch?: () => void;
  onOpenPromptJump?: () => void;
  onToggleTerminal: () => void;
  onToggleSidebar: () => void;
  onToggleInspector: () => void;
  onToggleDetail?: () => void;
  onAdjustZoom: (delta: number) => void;
  onResetZoom: () => void;
  onResetToHome: () => void;
  onInterruptTurn: () => Promise<void> | void;
  onSwitchPreviousSession?: () => void;
  onNavigateSessionHistory?: (delta: -1 | 1) => void;
}

export function useDesktopShortcuts({
  keybindings,
  previewSupported,
  paletteOpen,
  globalSearchOpen = false,
  projectModalOpen,
  orchModalOpen,
  settingsOpen,
  takeoverConfirmOpen,
  lightboxOpen,
  activeThreadId = '',
  transcriptSearchOpen = false,
  promptJumpOpen = false,
  activeOrchRunId,
  activeTurnId,
  pendingTurn,
  cycleModeListLength,
  cycleMode,
  setPaletteOpen,
  setPreviewOpen,
  onOpenTranscriptSearch,
  onCloseTranscriptSearch,
  onOpenGlobalSearch,
  onOpenPromptJump,
  onToggleTerminal,
  onToggleSidebar,
  onToggleInspector,
  onToggleDetail,
  onAdjustZoom,
  onResetZoom,
  onResetToHome,
  onInterruptTurn,
  onSwitchPreviousSession,
  onNavigateSessionHistory,
}: UseDesktopShortcutsDeps): void {
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (document.body.dataset.mxCapturingShortcut === 'true') return;

      const hasDomOverlay = Boolean(
        document.querySelector(
          '.mx-modal-backdrop, .mx-menu-popover, .mx-popup-menu, .mx-popover, .mx-cascade-anchor, .mx-lightbox-backdrop, .mx-mermaid-modal-backdrop, .mx-preview-annotate-overlay',
        ),
      );
      const anyModalOpen =
        paletteOpen ||
        globalSearchOpen ||
        promptJumpOpen ||
        projectModalOpen ||
        orchModalOpen ||
        settingsOpen ||
        takeoverConfirmOpen ||
        lightboxOpen ||
        hasDomOverlay;

      const inTerminal =
        typeof document !== 'undefined' &&
        document.activeElement instanceof Element &&
        Boolean(document.activeElement.closest('.mx-term-drawer, .xterm'));

      const kb = keybindings;
      const evSpec = eventToKeySpec(e);
      const boundSpecs = new Set(Object.values(kb));
      const blockingModalOpen =
        projectModalOpen || orchModalOpen || settingsOpen || takeoverConfirmOpen || lightboxOpen;

      if (matchesKeySpec(e, kb.toggle_terminal) && !anyModalOpen) {
        if (inTerminal && (evSpec === 'shift+tab' || evSpec === 'alt+enter')) return;
        e.preventDefault();
        onToggleTerminal();
        return;
      }

      if (inTerminal) return;

      if ((matchesKeySpec(e, kb.palette) || (!boundSpecs.has('ctrl+p') && evSpec === 'ctrl+p')) && !blockingModalOpen) {
        if (!anyModalOpen || paletteOpen) {
          e.preventDefault();
          setPaletteOpen((v) => !v);
          return;
        }
      }

      const mod = e.ctrlKey || e.metaKey;
      if (
        mod &&
        e.shiftKey &&
        !e.altKey &&
        e.key.toLowerCase() === 'f' &&
        !anyModalOpen &&
        onOpenGlobalSearch
      ) {
        e.preventDefault();
        onOpenGlobalSearch();
        return;
      }
      if (
        activeThreadId &&
        !activeOrchRunId &&
        !blockingModalOpen &&
        !paletteOpen &&
        !globalSearchOpen &&
        !promptJumpOpen &&
        !hasDomOverlay &&
        mod &&
        !e.altKey &&
        !e.shiftKey
      ) {
        const keyLower = e.key.toLowerCase();
        if (keyLower === 'f' && onOpenTranscriptSearch) {
          e.preventDefault();
          onOpenTranscriptSearch();
          return;
        }
        if (keyLower === 'g' && onOpenPromptJump) {
          e.preventDefault();
          onOpenPromptJump();
          return;
        }
      }

      if (anyModalOpen) return;

      const isAltM = e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && (e.code === 'KeyM' || e.key.toLowerCase() === 'm');
      const isShiftTab =
        (e.key === 'Tab' || e.key === 'ISO_Left_Tab') && e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey;

      if (
        matchesKeySpec(e, kb.toggle_mode) ||
        (kb.toggle_mode === 'ctrl+m' &&
          ((!boundSpecs.has('alt+m') && isAltM) || (!boundSpecs.has('shift+tab') && isShiftTab)))
      ) {
        if (activeOrchRunId) return;
        if (cycleModeListLength > 0) {
          e.preventDefault();
          e.stopPropagation();
          cycleMode();
        }
        return;
      }

      if (matchesKeySpec(e, kb.toggle_sidebar)) {
        e.preventDefault();
        onToggleSidebar();
        return;
      }
      if (matchesKeySpec(e, kb.toggle_preview) && previewSupported) {
        e.preventDefault();
        setPreviewOpen((v) => !v);
        return;
      }
      if (matchesKeySpec(e, kb.toggle_inspector)) {
        e.preventDefault();
        onToggleInspector();
        return;
      }
      if (onToggleDetail && matchesKeySpec(e, kb.toggle_detail)) {
        e.preventDefault();
        onToggleDetail();
        return;
      }

      if (matchesKeySpec(e, kb.zoom_in, !boundSpecs.has('ctrl+shift+='))) {
        e.preventDefault();
        onAdjustZoom(10);
        return;
      }
      if (matchesKeySpec(e, kb.zoom_out)) {
        e.preventDefault();
        onAdjustZoom(-10);
        return;
      }
      if (matchesKeySpec(e, kb.zoom_reset)) {
        e.preventDefault();
        onResetZoom();
        return;
      }

      if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'n' && !anyModalOpen) {
        e.preventDefault();
        onResetToHome();
        return;
      }
      if (e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && e.key === 'Tab' && !anyModalOpen) {
        if (onSwitchPreviousSession) {
          e.preventDefault();
          onSwitchPreviousSession();
          return;
        }
      }
      if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && !anyModalOpen) {
        if (e.key === 'ArrowLeft' && onNavigateSessionHistory) {
          e.preventDefault();
          onNavigateSessionHistory(-1);
          return;
        }
        if (e.key === 'ArrowRight' && onNavigateSessionHistory) {
          e.preventDefault();
          onNavigateSessionHistory(1);
          return;
        }
      }
      if (
        e.key === 'Escape' &&
        transcriptSearchOpen &&
        !anyModalOpen &&
        !e.defaultPrevented
      ) {
        e.preventDefault();
        onCloseTranscriptSearch?.();
        return;
      }
      if (
        e.key === 'Escape' &&
        !anyModalOpen &&
        !transcriptSearchOpen &&
        !e.defaultPrevented &&
        !activeOrchRunId &&
        (activeTurnId || pendingTurn)
      ) {
        e.preventDefault();
        void onInterruptTurn();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [
    activeOrchRunId,
    activeThreadId,
    activeTurnId,
    cycleMode,
    cycleModeListLength,
    keybindings,
    lightboxOpen,
    onAdjustZoom,
    onCloseTranscriptSearch,
    onInterruptTurn,
    onOpenGlobalSearch,
    onOpenPromptJump,
    onOpenTranscriptSearch,
    onResetToHome,
    onResetZoom,
    onSwitchPreviousSession,
    onNavigateSessionHistory,
    onToggleDetail,
    onToggleInspector,
    onToggleSidebar,
    onToggleTerminal,
    orchModalOpen,
    paletteOpen,
    globalSearchOpen,
    pendingTurn,
    previewSupported,
    projectModalOpen,
    promptJumpOpen,
    setPaletteOpen,
    setPreviewOpen,
    settingsOpen,
    takeoverConfirmOpen,
    transcriptSearchOpen,
  ]);
}
