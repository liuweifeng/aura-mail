import { useLayoutEffect } from 'react';

/** 选中项变化，或这份列表的内容真正到达之后，把对应行滚进可视区。 */
export function useScrollSelectedMessage(selectedMessageId: string | null, scrollToken: string) {
  useLayoutEffect(() => {
    if (!selectedMessageId) return;
    let cancelled = false;
    const scroll = () => {
      if (cancelled) return false;
      const escapedId = CSS.escape(selectedMessageId);
      const el =
        document.querySelector<HTMLElement>(`[data-msg-id="${escapedId}"]`) ??
        // 折叠组内选中的非最新邮件不可见时，滚动到该会话代表行。
        document.querySelector<HTMLElement>(`[data-scroll-msg-id="${escapedId}"]`);
      if (!el) return false;
      el.scrollIntoView({ block: 'nearest' });
      return true;
    };
    if (scroll()) {
      return () => {
        cancelled = true;
      };
    }
    const frame = requestAnimationFrame(() => {
      scroll();
    });
    return () => {
      cancelled = true;
      cancelAnimationFrame(frame);
    };
  }, [selectedMessageId, scrollToken]);
}
