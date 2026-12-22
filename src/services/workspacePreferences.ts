/**
 * 工作区轻量偏好编解码（纯函数，便于在 Node 单测中直接覆盖）。
 * 现有 workspace.json / localStorage 快照可能来自旧版本，读取时保持宽容：
 * 缺失或损坏一律回落到默认值，写入时尽量保留同一 JSON 文档里的其他字段。
 */

export const DEFAULT_THREAD_GROUPING = false;

export function parseThreadGroupingPreference(raw: string | null | undefined): boolean {
  if (!raw) return DEFAULT_THREAD_GROUPING;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const value = (parsed as { threadGrouping?: unknown }).threadGrouping;
      return typeof value === 'boolean' ? value : DEFAULT_THREAD_GROUPING;
    }
  } catch {
    // 旧快照损坏时不影响应用启动
  }
  return DEFAULT_THREAD_GROUPING;
}

export function mergeThreadGroupingPreference(
  raw: string | null | undefined,
  enabled: boolean
): string {
  let doc: Record<string, unknown> = {};
  if (raw) {
    try {
      const parsed: unknown = JSON.parse(raw);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        doc = { ...(parsed as Record<string, unknown>) };
      }
    } catch {
      // 忽略损坏快照，写入干净的偏好文档
    }
  }
  return JSON.stringify({ ...doc, threadGrouping: enabled === true });
}
