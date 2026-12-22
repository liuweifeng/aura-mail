import React, { useEffect, useState } from 'react';
import { Clock, Loader2, RotateCcw, ShieldAlert, X } from 'lucide-react';
import { Portal, Z_LAYER } from './FloatingLayer';
import {
  formatSendQueueCountdown,
  formatSendQueueSubject,
  sendQueueProgressPercent,
  visibleSendQueueItems,
} from '../services/sendQueue';
import type { PendingSendViewLike, SendQueueFailure } from '../services/sendQueue';

export interface SendQueueToastProps {
  items: PendingSendViewLike[];
  failures: SendQueueFailure[];
  onCancel: (queueId: string) => void;
  onSendNow: (queueId: string) => void;
  onOpenDraft: (failure: SendQueueFailure) => void;
  onDismissFailure: (queueId: string) => void;
}

/**
 * Undo Send 全局发送队列 Toast：
 * - 固定悬浮于底部居中上方，留足底部安全区，不遮挡阅读区底部操作胶囊；
 * - 最多垂直堆叠 3 条倒计时发送条目，提供「撤销」「立即发送」；
 * - 失败/结果未知条目保留为可关闭警示条，明确提示草稿已保留与避免重复发送。
 */
export const SendQueueToast: React.FC<SendQueueToastProps> = ({
  items,
  failures,
  onCancel,
  onSendNow,
  onOpenDraft,
  onDismissFailure,
}) => {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const hasQueued = items.some((item) => item.state === 'queued');

  useEffect(() => {
    if (!hasQueued) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 200);
    return () => window.clearInterval(timer);
  }, [hasQueued]);

  if (items.length === 0 && failures.length === 0) return null;

  const { visible, hiddenCount } = visibleSendQueueItems(items);

  return (
    <Portal>
      <div
        style={{ zIndex: Z_LAYER.toast }}
        className="pointer-events-none fixed bottom-16 left-1/2 flex w-[min(420px,calc(100vw-32px))] -translate-x-1/2 flex-col gap-2"
      >
        {visible.map((item) => {
          const subject = formatSendQueueSubject(item.subject);
          const dispatching = item.state === 'dispatching';
          const countdown = formatSendQueueCountdown(item.sendAtMs, nowMs);
          const progress = dispatching
            ? 100
            : sendQueueProgressPercent(item.sendAtMs, item.createdAtMs, nowMs);
          return (
            <div
              key={item.id}
              role="status"
              aria-live="polite"
              data-send-queue-state={item.state}
              className="glass-capsule pointer-events-auto relative overflow-hidden rounded-2xl border border-black/[0.08] px-3.5 py-2.5 shadow-[0_10px_28px_rgba(15,23,42,0.12)]"
            >
              <div className="flex min-h-[42px] items-center gap-2.5">
                <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-blue-500/10 text-blue-600">
                  {dispatching ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Clock className="h-3.5 w-3.5" />
                  )}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-[12.5px] font-medium text-zinc-900">
                    {dispatching
                      ? `正在发送「${subject}」…`
                      : `正在发送「${subject}」… ${countdown}`}
                  </div>
                  <div className="mt-0.5 truncate text-[11px] text-zinc-500">
                    {dispatching ? '已进入发送通道，无法撤销' : '倒计时结束前可撤销并返回撰写窗口'}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  {dispatching ? (
                    <span className="inline-flex h-7 items-center gap-1 rounded-lg bg-black/[0.05] px-2.5 text-[11.5px] font-medium text-zinc-500">
                      <Loader2 className="h-3 w-3 animate-spin" />
                      <span>发送中</span>
                    </span>
                  ) : (
                    <>
                      <button
                        type="button"
                        onClick={() => onCancel(item.id)}
                        aria-label={`撤销发送「${subject}」`}
                        className="inline-flex h-7 items-center gap-1 rounded-lg bg-blue-600 px-2.5 text-[11.5px] font-medium text-white transition hover:bg-blue-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40"
                      >
                        <RotateCcw className="h-3 w-3" />
                        <span>撤销</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => onSendNow(item.id)}
                        aria-label={`立即发送「${subject}」`}
                        title="跳过剩余倒计时立即发送"
                        className="inline-flex h-7 items-center rounded-lg border border-black/[0.08] bg-white px-2.5 text-[11.5px] font-medium text-zinc-700 transition hover:bg-zinc-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40"
                      >
                        立即发送
                      </button>
                    </>
                  )}
                </div>
              </div>
              <div className="absolute inset-x-0 bottom-0 h-[2px] bg-black/[0.05]" aria-hidden="true">
                <div
                  className={`h-full bg-blue-500 ${dispatching ? 'animate-pulse' : 'transition-[width] duration-200 ease-linear'}`}
                  style={{ width: `${progress}%` }}
                />
              </div>
            </div>
          );
        })}

        {hiddenCount > 0 && (
          <div className="glass-capsule pointer-events-auto rounded-full border border-black/[0.08] px-3 py-1 text-center text-[11px] font-medium text-zinc-600">
            另有 {hiddenCount} 封邮件正在排队等待发送
          </div>
        )}

        {failures.map((failure) => (
          <div
            key={failure.queueId}
            role="alert"
            className="glass-capsule pointer-events-auto flex items-start gap-2.5 rounded-2xl border border-amber-500/25 bg-amber-50/92 px-3.5 py-2.5 shadow-[0_10px_28px_rgba(15,23,42,0.12)]"
          >
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600" />
            <div className="min-w-0 flex-1">
              <div className="truncate text-[12.5px] font-medium text-amber-950">
                「{failure.subject}」发送未确认
              </div>
              <div className="mt-0.5 text-[11px] leading-relaxed text-amber-800">
                {failure.error}
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              <button
                type="button"
                onClick={() => onOpenDraft(failure)}
                className="inline-flex h-7 items-center rounded-lg border border-amber-500/30 bg-white px-2.5 text-[11.5px] font-medium text-amber-900 transition hover:bg-amber-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-amber-500/40"
              >
                打开草稿
              </button>
              <button
                type="button"
                onClick={() => onDismissFailure(failure.queueId)}
                aria-label="关闭发送失败提示"
                className="rounded-md p-1 text-amber-600/80 transition hover:bg-amber-500/10 hover:text-amber-800 focus:outline-none focus-visible:ring-2 focus-visible:ring-amber-500/40"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        ))}
      </div>
    </Portal>
  );
};
