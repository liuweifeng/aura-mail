/** 真·稍后处理的时间预设与自定义时间校验纯函数（方便 Node 单测直连）。 */

export type SnoozePresetId = 'tonight' | 'tomorrow-morning' | 'next-monday' | 'three-hours';

export interface SnoozePreset {
  id: SnoozePresetId;
  label: string;
  until: string;
}

export interface CustomSnoozeValidation {
  ok: boolean;
  until?: string;
  error?: string;
}

const RFC3339_RE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;
const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const TIME_RE = /^(\d{2}):(\d{2})$/;

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

/** 输出无毫秒的 UTC RFC3339（YYYY-MM-DDTHH:mm:ssZ），与后端定长存储格式完全一致。 */
export function formatRFC3339UTC(date: Date): string {
  return date.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

function localDate(now: Date, dayOffset: number, hours: number, minutes = 0): Date {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + dayOffset, hours, minutes, 0, 0);
}

function localTimeLabel(date: Date): string {
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

function sameLocalDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

function isNextLocalDay(candidate: Date, now: Date): boolean {
  const tomorrow = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 0, 0, 0, 0);
  return sameLocalDay(candidate, tomorrow);
}

/**
 * 按当前本地时间生成确定性稍后预设：
 * - 今晚：18:00 前 → 今晚 18:00；18:00–20:00 → 今晚 20:00；20:00–22:00 → 今晚 22:00；22:00 后隐藏；
 * - 明早 09:00（本地次日 09:00）；
 * - 下周一 09:00（始终严格晚于今天的下一个周一）；
 * - 3 小时后（与菜单栏快捷推迟行为对齐）。
 */
export function buildSnoozePresets(now: Date): SnoozePreset[] {
  const presets: SnoozePreset[] = [];
  const minutesOfDay = now.getHours() * 60 + now.getMinutes();

  let tonightHour: number | null = null;
  if (minutesOfDay < 18 * 60) tonightHour = 18;
  else if (minutesOfDay < 20 * 60) tonightHour = 20;
  else if (minutesOfDay < 22 * 60) tonightHour = 22;
  if (tonightHour !== null) {
    const target = localDate(now, 0, tonightHour);
    if (target.getTime() > now.getTime()) {
      presets.push({
        id: 'tonight',
        label: `今晚 ${pad2(tonightHour)}:00`,
        until: formatRFC3339UTC(target),
      });
    }
  }

  presets.push({
    id: 'tomorrow-morning',
    label: '明早 09:00',
    until: formatRFC3339UTC(localDate(now, 1, 9)),
  });

  const daysUntilMonday = (1 - now.getDay() + 7) % 7 || 7;
  presets.push({
    id: 'next-monday',
    label: '下周一 09:00',
    until: formatRFC3339UTC(localDate(now, daysUntilMonday, 9)),
  });

  presets.push({
    id: 'three-hours',
    label: '3 小时后',
    until: formatRFC3339UTC(new Date(now.getTime() + 3 * 60 * 60 * 1000)),
  });

  return presets;
}

/** 将 RFC3339 格式化为友好中文；未迁移的旧中文文案或非法值原样回退显示。 */
export function formatSnoozeLabel(untilRFC3339: string, now: Date): string {
  const raw = (untilRFC3339 ?? '').trim();
  if (!raw) return '';
  if (!RFC3339_RE.test(raw)) return untilRFC3339;
  const target = new Date(raw);
  if (Number.isNaN(target.getTime())) return untilRFC3339;
  const time = localTimeLabel(target);
  if (sameLocalDay(target, now)) return `今天 ${time}`;
  if (isNextLocalDay(target, now)) {
    if (target.getHours() === 9 && target.getMinutes() === 0) return '明早 09:00';
    return `明天 ${time}`;
  }
  const datePart =
    target.getFullYear() === now.getFullYear()
      ? `${target.getMonth() + 1}月${target.getDate()}日`
      : `${target.getFullYear()}年${target.getMonth() + 1}月${target.getDate()}日`;
  return `${datePart} ${time}`;
}

/** 校验自定义日期（YYYY-MM-DD）与时间（HH:mm），必须晚于当前时间至少 1 分钟。 */
export function validateCustomSnooze(
  dateStr: string,
  timeStr: string,
  now: Date
): CustomSnoozeValidation {
  const date = dateStr.trim();
  const time = timeStr.trim();
  if (!date || !time) {
    return { ok: false, error: '请选择完整的日期和时间' };
  }
  const d = DATE_RE.exec(date);
  const t = TIME_RE.exec(time);
  if (!d || !t) {
    return { ok: false, error: '日期或时间格式无效' };
  }
  const year = Number(d[1]);
  const month = Number(d[2]);
  const day = Number(d[3]);
  const hour = Number(t[1]);
  const minute = Number(t[2]);
  if (
    month < 1 ||
    month > 12 ||
    day < 1 ||
    day > 31 ||
    hour < 0 ||
    hour > 23 ||
    minute < 0 ||
    minute > 59
  ) {
    return { ok: false, error: '日期或时间格式无效' };
  }
  const target = new Date(year, month - 1, day, hour, minute, 0, 0);
  if (
    target.getFullYear() !== year ||
    target.getMonth() !== month - 1 ||
    target.getDate() !== day
  ) {
    return { ok: false, error: '日期或时间格式无效' };
  }
  if (target.getTime() < now.getTime() + 60_000) {
    return { ok: false, error: '自定义时间需晚于当前时间至少 1 分钟' };
  }
  return { ok: true, until: formatRFC3339UTC(target) };
}
