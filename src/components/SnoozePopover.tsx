import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CLOSE_FLOATING_EVENT,
  Portal,
  Z_LAYER,
  computeAnchoredLayerRect,
  getUiZoom,
} from './FloatingLayer';
import {
  buildSnoozePresets,
  formatSnoozeLabel,
  validateCustomSnooze,
} from '../services/snoozePresets';

export interface SnoozePopoverProps {
  open: boolean;
  messageId: string;
  subject?: string;
  /** 当前已设置的稍后时间（RFC3339）；非空时顶部提供「立即移回收件箱」 */
  currentUntil?: string;
  anchorRect?: DOMRect | null;
  onClose: () => void;
  onSnoozeCommit: (messageId: string, untilRFC3339: string) => void;
}

/**
 * 轻量稍后处理选择器（Portal + 统一浮层层级）：
 * - 预设项支持 ↑/↓ 移动、数字键 1-4 直选、Enter 确认、Esc 关闭并恢复焦点；
 * - 自定义时间展开原生 date/time 输入，非法时间通过 aria-invalid 与角色 alert 提示。
 */
export const SnoozePopover: React.FC<SnoozePopoverProps> = ({
  open,
  messageId,
  subject = '',
  currentUntil = '',
  anchorRect = null,
  onClose,
  onSnoozeCommit,
}) => {
  const [now, setNow] = useState(() => new Date());
  const [activeIndex, setActiveIndex] = useState(0);
  const [customOpen, setCustomOpen] = useState(false);
  const [dateStr, setDateStr] = useState('');
  const [timeStr, setTimeStr] = useState('');
  const [error, setError] = useState('');
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const dateInputRef = useRef<HTMLInputElement | null>(null);
  const previouslyFocusedRef = useRef<Element | null>(null);

  useEffect(() => {
    if (!open) return;
    previouslyFocusedRef.current = document.activeElement;
    setNow(new Date());
    setActiveIndex(0);
    setCustomOpen(false);
    setDateStr('');
    setTimeStr('');
    setError('');
    const raf = window.requestAnimationFrame(() => {
      dialogRef.current?.focus({ preventScroll: true });
    });
    return () => {
      window.cancelAnimationFrame(raf);
      const previous = previouslyFocusedRef.current as HTMLElement | null;
      previous?.focus?.({ preventScroll: true });
    };
  }, [open, messageId]);

  useEffect(() => {
    if (!open || !customOpen) return;
    const raf = window.requestAnimationFrame(() => {
      dateInputRef.current?.focus({ preventScroll: true });
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, customOpen]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      if (dialogRef.current?.contains(e.target as Node)) return;
      onClose();
    };
    const onCloseFloating = () => onClose();
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener(CLOSE_FLOATING_EVENT, onCloseFloating);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener(CLOSE_FLOATING_EVENT, onCloseFloating);
    };
  }, [open, onClose]);

  const presets = useMemo(() => buildSnoozePresets(now), [now]);

  const style = useMemo<React.CSSProperties | null>(() => {
    if (!open) return null;
    if (anchorRect) {
      const pos = computeAnchoredLayerRect(
        {
          left: anchorRect.left,
          right: anchorRect.right,
          top: anchorRect.top,
          bottom: anchorRect.bottom,
          width: anchorRect.width,
        },
        { width: 264, offset: 8, maxHeight: 420, align: 'start', zoom: getUiZoom() }
      );
      return {
        position: 'fixed',
        left: pos.left,
        top: pos.top,
        bottom: pos.bottom,
        width: pos.width,
        maxHeight: pos.maxHeight,
        zIndex: Z_LAYER.dropdown,
      };
    }
    return {
      position: 'fixed',
      left: '50%',
      top: '50%',
      transform: 'translate(-50%, -50%)',
      width: 280,
      maxHeight: 440,
      zIndex: Z_LAYER.dropdown,
    };
  }, [open, anchorRect]);

  const submitCustom = useCallback(() => {
    const result = validateCustomSnooze(dateStr, timeStr, now);
    if (!result.ok || !result.until) {
      setError(result.error ?? '自定义时间无效');
      return;
    }
    setError('');
    onSnoozeCommit(messageId, result.until);
  }, [dateStr, messageId, now, onSnoozeCommit, timeStr]);

  if (!open || !style) return null;

  const totalOptions = presets.length + 1;
  const activeOptionId =
    activeIndex < presets.length
      ? `snooze-option-${presets[activeIndex].id}`
      : 'snooze-option-custom';

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      e.nativeEvent.stopImmediatePropagation?.();
      onClose();
      return;
    }
    const target = e.target as HTMLElement | null;
    const typing =
      target?.tagName === 'INPUT' || target?.tagName === 'TEXTAREA' || target?.tagName === 'SELECT';
    if (typing) {
      if (e.key === 'Enter' && customOpen) {
        e.preventDefault();
        submitCustom();
      }
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIndex((index) => (index + 1) % totalOptions);
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((index) => (index - 1 + totalOptions) % totalOptions);
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      const preset = presets[activeIndex];
      if (preset) {
        onSnoozeCommit(messageId, preset.until);
        return;
      }
      setCustomOpen(true);
      if (customOpen) submitCustom();
      return;
    }
    if (/^[1-9]$/.test(e.key)) {
      const index = Number(e.key) - 1;
      const preset = presets[index];
      if (preset) {
        e.preventDefault();
        onSnoozeCommit(messageId, preset.until);
      }
    }
  };

  return (
    <Portal>
      <div
        ref={dialogRef}
        role="dialog"
        aria-label="选择稍后处理时间"
        aria-modal="false"
        aria-activedescendant={activeOptionId}
        tabIndex={-1}
        style={style}
        onKeyDown={handleKeyDown}
        className="glass-capsule overflow-y-auto rounded-2xl border border-black/[0.08] p-2 text-zinc-900 shadow-[0_18px_50px_rgba(15,23,42,0.18)] outline-none"
      >
        <div className="flex items-center justify-between gap-2 px-2 pt-1 pb-1.5">
          <div className="min-w-0">
            <div className="text-[12px] font-semibold text-zinc-900">稍后处理</div>
            {subject.trim() && (
              <div className="mt-0.5 truncate text-[10.5px] text-zinc-500">{subject}</div>
            )}
          </div>
        </div>

        {currentUntil.trim() && (
          <button
            type="button"
            onClick={() => onSnoozeCommit(messageId, '')}
            className="mb-1.5 flex w-full items-center justify-between gap-2 rounded-xl border border-amber-500/20 bg-amber-50/80 px-2.5 py-2 text-left text-[11.5px] font-medium text-amber-800 transition hover:bg-amber-50"
          >
            <span>立即移回收件箱（取消稍后）</span>
            <span className="shrink-0 text-[10.5px] font-normal text-amber-700/80">
              当前 {formatSnoozeLabel(currentUntil, now)}
            </span>
          </button>
        )}

        <div
          role="menu"
          aria-label="稍后处理预设"
          className="space-y-0.5"
        >
          {presets.map((preset, index) => {
            const active = activeIndex === index;
            const secondary = formatSnoozeLabel(preset.until, now);
            return (
              <button
                key={preset.id}
                id={`snooze-option-${preset.id}`}
                type="button"
                role="menuitem"
                tabIndex={-1}
                aria-current={active ? 'true' : undefined}
                onMouseEnter={() => setActiveIndex(index)}
                onClick={() => onSnoozeCommit(messageId, preset.until)}
                className={`flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left text-[12px] transition ${
                  active
                    ? 'bg-blue-500/12 font-semibold text-blue-700'
                    : 'text-zinc-700 hover:bg-black/[0.04]'
                }`}
              >
                <span>{preset.label}</span>
                {secondary !== preset.label && (
                  <span className="shrink-0 text-[10.5px] font-normal tabular-nums text-zinc-400">
                    {secondary}
                  </span>
                )}
              </button>
            );
          })}
          <button
            id="snooze-option-custom"
            type="button"
            role="menuitem"
            tabIndex={-1}
            aria-expanded={customOpen}
            aria-current={activeIndex === presets.length ? 'true' : undefined}
            onMouseEnter={() => setActiveIndex(presets.length)}
            onClick={() => setCustomOpen((openNow) => !openNow)}
            className={`flex w-full items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-left text-[12px] transition ${
              activeIndex === presets.length
                ? 'bg-blue-500/12 font-semibold text-blue-700'
                : 'text-zinc-700 hover:bg-black/[0.04]'
            }`}
          >
            <span>自定义时间…</span>
            <span className="text-[10.5px] font-normal text-zinc-400">日期与时刻</span>
          </button>
        </div>

        {customOpen && (
          <form
            className="mt-1.5 space-y-2 rounded-xl border border-black/[0.06] bg-white/70 p-2.5"
            onSubmit={(e) => {
              e.preventDefault();
              submitCustom();
            }}
          >
            <div className="flex items-center gap-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 text-[10.5px] text-zinc-500">
                <span>日期</span>
                <input
                  ref={dateInputRef}
                  type="date"
                  value={dateStr}
                  aria-invalid={Boolean(error)}
                  onChange={(e) => {
                    setDateStr(e.target.value);
                    if (error) setError('');
                  }}
                  className="h-7 w-full rounded-lg border border-black/[0.08] bg-white px-2 text-[11.5px] text-zinc-800 focus:border-blue-400 focus:outline-none"
                />
              </label>
              <label className="flex w-[92px] shrink-0 flex-col gap-1 text-[10.5px] text-zinc-500">
                <span>时间</span>
                <input
                  type="time"
                  value={timeStr}
                  aria-invalid={Boolean(error)}
                  onChange={(e) => {
                    setTimeStr(e.target.value);
                    if (error) setError('');
                  }}
                  className="h-7 w-full rounded-lg border border-black/[0.08] bg-white px-2 text-[11.5px] text-zinc-800 focus:border-blue-400 focus:outline-none"
                />
              </label>
            </div>
            {error && (
              <p role="alert" className="text-[11px] leading-snug text-rose-600">
                {error}
              </p>
            )}
            <button
              type="submit"
              className="h-7 w-full rounded-lg bg-zinc-900 text-[11.5px] font-medium text-white transition hover:bg-zinc-800"
            >
              设定提醒
            </button>
          </form>
        )}
      </div>
    </Portal>
  );
};
