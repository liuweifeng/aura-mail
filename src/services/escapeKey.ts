/**
 * Esc 键消费与全局优先级判断。
 * 用于保证最上层提示（如发信防呆确认浮层）消费 Esc 后，事件不会继续冒泡到 App
 * 的全局 window keydown 监听，避免把下层撰写窗口一并关闭。
 */

export interface EscapeEventLike {
  key: string;
  defaultPrevented?: boolean;
  isComposing?: boolean;
  preventDefault(): void;
  stopPropagation(): void;
  stopImmediatePropagation?: () => void;
}

/** 最上层提示消费 Esc：仅处理尚未被消费且不处于中文输入法组合态的 Escape，阻止默认行为与继续传播。 */
export function consumeEscapeKey(event: EscapeEventLike): boolean {
  if (event.key !== 'Escape' || event.defaultPrevented === true || event.isComposing === true) {
    return false;
  }
  event.preventDefault();
  event.stopPropagation();
  event.stopImmediatePropagation?.();
  return true;
}

/** 全局 Esc 快捷键只处理尚未被上层浮层消费的事件；defaultPrevented 为 true 时直接放行。 */
export function shouldHandleGlobalEscape(event: {
  key: string;
  defaultPrevented?: boolean;
}): boolean {
  return event.key === 'Escape' && event.defaultPrevented !== true;
}
