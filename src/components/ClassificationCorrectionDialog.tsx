import React, { useEffect, useRef, useState } from 'react';
import { Check, Loader2, Sparkles, X } from 'lucide-react';
import type { MessageSummary } from '../services/mailClient';
import type { CorrectionAccountScope, ClassificationScope } from '../services/classificationRules';
import {
  CORRECTION_SCOPES,
  CORRECTION_TARGETS,
  correctionScopeAvailable,
  normalizeRuleEmail,
  ruleMatchLabel,
} from '../services/classificationRules';
import { Portal, Z_LAYER } from './FloatingLayer';

export interface ClassificationCorrectionSubmit {
  message: MessageSummary;
  scope: ClassificationScope;
  actionCategory: string;
  accountScope: CorrectionAccountScope;
}

interface ClassificationCorrectionDialogProps {
  target: MessageSummary | null;
  saving?: boolean;
  onClose: () => void;
  onSubmit: (payload: ClassificationCorrectionSubmit) => void | Promise<void>;
}

/** 「修正分类」对话框：目标分类 × 生效范围 × 账号作用域，0ms 本地生效并支持撤销。 */
export const ClassificationCorrectionDialog: React.FC<ClassificationCorrectionDialogProps> = ({
  target,
  saving = false,
  onClose,
  onSubmit,
}) => {
  const [actionCategory, setActionCategory] = useState('action');
  const [scope, setScope] = useState<ClassificationScope>('message');
  const [accountScope, setAccountScope] = useState<CorrectionAccountScope>('account');
  const previouslyFocusedRef = useRef<HTMLElement | null>(null);
  const firstControlRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!target) return;
    setActionCategory('action');
    setScope('message');
    setAccountScope('account');
    previouslyFocusedRef.current = document.activeElement as HTMLElement | null;
    const timer = window.setTimeout(() => {
      firstControlRef.current?.focus({ preventScroll: true });
    }, 0);
    return () => {
      window.clearTimeout(timer);
      const previous = previouslyFocusedRef.current;
      if (previous && document.contains(previous) && typeof previous.focus === 'function') {
        previous.focus({ preventScroll: true });
      }
      previouslyFocusedRef.current = null;
    };
  }, [target?.id]);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !saving) {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [target, saving, onClose]);

  if (!target) return null;

  const senderEmail = normalizeRuleEmail(target.senderEmail);
  const senderAvailable = correctionScopeAvailable(target, 'sender');
  const domainAvailable = correctionScopeAvailable(target, 'domain');
  const emailValid = senderEmail !== '';

  const submit = () => {
    if (saving) return;
    if (!correctionScopeAvailable(target, scope)) return;
    void onSubmit({ message: target, scope, actionCategory, accountScope });
  };

  return (
    <Portal>
      <div
        onClick={() => {
          if (!saving) onClose();
        }}
        style={{ zIndex: Z_LAYER.modal }}
        className="fixed inset-0 flex items-center justify-center bg-zinc-950/25 p-6 backdrop-blur-[4px]"
      >
        <div
          onClick={(e) => e.stopPropagation()}
          role="dialog"
          aria-modal="true"
          aria-label="修正分类"
          onKeyDown={(e) => {
            if (e.key !== 'Enter' || saving) return;
            const tag = (e.target as HTMLElement | null)?.tagName;
            const modifierSubmit = e.metaKey || e.ctrlKey;
            const plainSubmit = tag !== 'BUTTON' && tag !== 'SELECT' && tag !== 'INPUT' && tag !== 'TEXTAREA';
            if (modifierSubmit || plainSubmit) {
              e.preventDefault();
              submit();
            }
          }}
          className="glass-capsule w-full max-w-[460px] rounded-2xl border border-black/[0.08] bg-white/95 p-5 shadow-[0_20px_60px_rgba(15,23,42,0.22)]"
        >
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <div className="flex items-center gap-2 text-[14px] font-semibold text-zinc-900">
                <Sparkles className="h-4 w-4 text-indigo-600" />
                <span>修正分类</span>
              </div>
              <p className="mt-1 line-clamp-1 text-[12px] text-zinc-500">
                {target.subject || '（无主题邮件）'}
              </p>
              <p className="mt-0.5 truncate font-mono text-[11px] text-zinc-400">
                {emailValid ? senderEmail : '发件人邮箱无效 · 仅支持「仅此封」'}
              </p>
            </div>
            <button
              type="button"
              disabled={saving}
              onClick={onClose}
              aria-label="关闭"
              className="rounded-lg p-1 text-zinc-400 transition hover:bg-black/[0.05] hover:text-zinc-700 disabled:opacity-40"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="mt-4">
            <div className="mb-1.5 text-[11px] font-semibold text-zinc-500">目标分类</div>
            <div className="grid grid-cols-3 gap-2">
              {CORRECTION_TARGETS.map((item, index) => {
                const active = actionCategory === item.value;
                return (
                  <button
                    key={item.value}
                    ref={index === 0 ? firstControlRef : undefined}
                    type="button"
                    onClick={() => setActionCategory(item.value)}
                    className={`rounded-xl border px-2.5 py-2 text-[12px] font-medium transition ${
                      active
                        ? 'border-blue-500/40 bg-blue-50 text-blue-700'
                        : 'border-black/[0.07] bg-zinc-50 text-zinc-600 hover:bg-white'
                    }`}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="mt-4">
            <div className="mb-1.5 text-[11px] font-semibold text-zinc-500">生效范围</div>
            <div className="space-y-1.5">
              {CORRECTION_SCOPES.map((item) => {
                const available =
                  item.value === 'message'
                    ? true
                    : item.value === 'sender'
                      ? senderAvailable
                      : domainAvailable;
                const active = scope === item.value;
                const hint =
                  !available && item.value === 'sender'
                    ? '发件人邮箱无效，不可按发件人建规则'
                    : !available && item.value === 'domain'
                      ? '发件人域名无效，不可按域名建规则'
                      : '';
                return (
                  <button
                    key={item.value}
                    type="button"
                    disabled={!available}
                    title={hint || undefined}
                    onClick={() => available && setScope(item.value)}
                    className={`flex w-full items-center justify-between rounded-xl border px-3 py-2 text-left text-[12px] transition ${
                      !available
                        ? 'cursor-not-allowed border-black/[0.04] bg-zinc-50/60 text-zinc-300'
                        : active
                          ? 'border-blue-500/40 bg-blue-50/70 text-blue-800'
                          : 'border-black/[0.07] bg-white text-zinc-700 hover:bg-zinc-50'
                    }`}
                  >
                    <span>
                      <span className="font-medium">{item.label}</span>
                      {item.value !== 'message' && available && (
                        <span className="ml-2 font-mono text-[10.5px] text-zinc-400">
                          {ruleMatchLabel({
                            id: '',
                            accountId: '',
                            matchType: item.value === 'sender' ? 'sender_email' : 'sender_domain',
                            matchValue:
                              item.value === 'sender'
                                ? senderEmail
                                : senderEmail.slice(senderEmail.lastIndexOf('@') + 1),
                            actionCategory: '',
                            isVip: false,
                            priorityOverride: '',
                            enabled: true,
                            note: '',
                            createdAt: 0,
                            updatedAt: 0,
                          })}
                        </span>
                      )}
                    </span>
                    {active && available && <Check className="h-3.5 w-3.5 shrink-0 text-blue-600" />}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="mt-4">
            <div className="mb-1.5 text-[11px] font-semibold text-zinc-500">账号作用域</div>
            <div className="flex items-center gap-2">
              {(
                [
                  { value: 'account', label: '仅当前账号' },
                  { value: 'all', label: '全部账号' },
                ] as { value: CorrectionAccountScope; label: string }[]
              ).map((item) => (
                <button
                  key={item.value}
                  type="button"
                  onClick={() => setAccountScope(item.value)}
                  className={`rounded-lg border px-2.5 py-1.5 text-[11.5px] font-medium transition ${
                    accountScope === item.value
                      ? 'border-blue-500/40 bg-blue-50 text-blue-700'
                      : 'border-black/[0.07] bg-zinc-50 text-zinc-600 hover:bg-white'
                  }`}
                >
                  {item.label}
                </button>
              ))}
              <span className="ml-auto text-[10.5px] text-zinc-400">本地 0ms · 零 Token</span>
            </div>
          </div>

          <div className="mt-5 flex items-center justify-end gap-2 border-t border-black/[0.05] pt-3">
            <button
              type="button"
              disabled={saving}
              onClick={onClose}
              className="rounded-xl border border-black/[0.08] bg-white px-3 py-1.5 text-[12px] font-medium text-zinc-600 transition hover:bg-zinc-50 disabled:opacity-50"
            >
              取消
            </button>
            <button
              type="button"
              disabled={saving || !correctionScopeAvailable(target, scope)}
              onClick={submit}
              className="inline-flex items-center gap-1.5 rounded-xl bg-zinc-900 px-4 py-1.5 text-[12px] font-medium text-white transition hover:bg-zinc-800 disabled:opacity-50"
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              <span>立即生效</span>
            </button>
          </div>
        </div>
      </div>
    </Portal>
  );
};
