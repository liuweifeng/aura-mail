import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildSnoozePresets,
  formatRFC3339UTC,
  formatSnoozeLabel,
  validateCustomSnooze,
} from './snoozePresets.ts';

function presetById(
  presets: ReturnType<typeof buildSnoozePresets>,
  id: ReturnType<typeof buildSnoozePresets>[number]['id']
) {
  return presets.find((preset) => preset.id === id);
}

test('周五上午生成今晚 18:00 / 明早 09:00 / 下周一 09:00 / 3 小时后预设', () => {
  const now = new Date(2026, 11, 18, 10, 0, 0, 0); // 周五
  const presets = buildSnoozePresets(now);
  assert.deepEqual(
    presets.map((p) => p.id),
    ['tonight', 'tomorrow-morning', 'next-monday', 'three-hours']
  );
  assert.deepEqual(presetById(presets, 'tonight'), {
    id: 'tonight',
    label: '今晚 18:00',
    until: formatRFC3339UTC(new Date(2026, 11, 18, 18, 0, 0, 0)),
  });
  assert.equal(
    presetById(presets, 'tomorrow-morning')?.until,
    formatRFC3339UTC(new Date(2026, 11, 19, 9, 0, 0, 0))
  );
  assert.equal(
    presetById(presets, 'next-monday')?.until,
    formatRFC3339UTC(new Date(2026, 11, 21, 9, 0, 0, 0))
  );
  assert.equal(
    presetById(presets, 'three-hours')?.until,
    formatRFC3339UTC(new Date(2026, 11, 18, 13, 0, 0, 0))
  );
  for (const preset of presets) {
    assert.match(preset.until, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
  }
});

test('周日与周一计算下一个周一 09:00（周一当天严格顺延 7 天）', () => {
  const sunday = new Date(2026, 11, 20, 10, 0, 0, 0);
  assert.equal(
    presetById(buildSnoozePresets(sunday), 'next-monday')?.until,
    formatRFC3339UTC(new Date(2026, 11, 21, 9, 0, 0, 0))
  );
  const monday = new Date(2026, 11, 21, 10, 0, 0, 0);
  assert.equal(
    presetById(buildSnoozePresets(monday), 'next-monday')?.until,
    formatRFC3339UTC(new Date(2026, 11, 28, 9, 0, 0, 0))
  );
});

test('晚间 18:00 后逐级推迟今晚预设，22:00 后隐藏', () => {
  const at1830 = new Date(2026, 11, 18, 18, 30, 0, 0);
  assert.equal(presetById(buildSnoozePresets(at1830), 'tonight')?.label, '今晚 20:00');
  assert.equal(
    presetById(buildSnoozePresets(at1830), 'tonight')?.until,
    formatRFC3339UTC(new Date(2026, 11, 18, 20, 0, 0, 0))
  );

  const at2000 = new Date(2026, 11, 18, 20, 0, 0, 0);
  assert.equal(presetById(buildSnoozePresets(at2000), 'tonight')?.label, '今晚 22:00');

  const at2100 = new Date(2026, 11, 18, 21, 0, 0, 0);
  const at2100Presets = buildSnoozePresets(at2100);
  assert.equal(presetById(at2100Presets, 'tonight')?.label, '今晚 22:00');
  assert.equal(
    presetById(at2100Presets, 'tonight')?.until,
    formatRFC3339UTC(new Date(2026, 11, 18, 22, 0, 0, 0))
  );

  const at2200 = new Date(2026, 11, 18, 22, 0, 0, 0);
  assert.equal(presetById(buildSnoozePresets(at2200), 'tonight'), undefined);
  assert.deepEqual(
    buildSnoozePresets(at2200).map((p) => p.id),
    ['tomorrow-morning', 'next-monday', 'three-hours']
  );
});

test('跨月跨年与跨午夜预设计算', () => {
  const now = new Date(2026, 11, 31, 23, 30, 0, 0); // 跨年前夜
  const presets = buildSnoozePresets(now);
  assert.equal(presetById(presets, 'tonight'), undefined);
  assert.equal(
    presetById(presets, 'tomorrow-morning')?.until,
    formatRFC3339UTC(new Date(2027, 0, 1, 9, 0, 0, 0))
  );
  assert.equal(
    presetById(presets, 'next-monday')?.until,
    formatRFC3339UTC(new Date(2027, 0, 4, 9, 0, 0, 0))
  );
  assert.equal(
    presetById(presets, 'three-hours')?.until,
    formatRFC3339UTC(new Date(2027, 0, 1, 2, 30, 0, 0))
  );
});

test('formatSnoozeLabel 格式化今天/明早/跨月/跨年并兜底旧中文文案', () => {
  const now = new Date(2026, 11, 22, 10, 0, 0, 0);
  assert.equal(
    formatSnoozeLabel(formatRFC3339UTC(new Date(2026, 11, 22, 18, 0, 0, 0)), now),
    '今天 18:00'
  );
  assert.equal(
    formatSnoozeLabel(formatRFC3339UTC(new Date(2026, 11, 23, 9, 0, 0, 0)), now),
    '明早 09:00'
  );
  assert.equal(
    formatSnoozeLabel(formatRFC3339UTC(new Date(2026, 11, 23, 14, 30, 0, 0)), now),
    '明天 14:30'
  );
  assert.equal(
    formatSnoozeLabel(formatRFC3339UTC(new Date(2026, 11, 28, 9, 0, 0, 0)), now),
    '12月28日 09:00'
  );
  assert.equal(
    formatSnoozeLabel(formatRFC3339UTC(new Date(2027, 0, 4, 9, 0, 0, 0)), now),
    '2027年1月4日 09:00'
  );
  assert.equal(formatSnoozeLabel('明天上午 09:00', now), '明天上午 09:00');
  assert.equal(formatSnoozeLabel('不是时间', now), '不是时间');
  assert.equal(formatSnoozeLabel('', now), '');
});

test('formatSnoozeLabel 按当前本地时区解析 UTC 与带偏移量的 RFC3339', () => {
  const now = new Date(2026, 5, 15, 12, 0, 0, 0);
  const tomorrowMorning = new Date(2026, 5, 16, 9, 0, 0, 0);
  const utc = formatRFC3339UTC(tomorrowMorning);
  assert.equal(formatSnoozeLabel(utc, now), '明早 09:00');

  // 同一瞬间改写为 +08:00 偏移量字符串，展示结果必须保持一致
  const shifted = new Date(tomorrowMorning.getTime() + 8 * 60 * 60 * 1000);
  const offsetISO = `${shifted.toISOString().slice(0, 19)}+08:00`;
  assert.equal(formatSnoozeLabel(offsetISO, now), '明早 09:00');

  // 预设输出必须是 UTC 定长 20 字符格式，避免时区偏移破坏后端字典序比较
  for (const preset of buildSnoozePresets(now)) {
    assert.equal(preset.until.length, 20);
    assert.ok(preset.until.endsWith('Z'));
  }
});

test('validateCustomSnooze 校验空值、非法格式、过去时间与至少 1 分钟边界', () => {
  const now = new Date(2026, 11, 22, 10, 0, 0, 0);
  assert.equal(validateCustomSnooze('', '09:00', now).ok, false);
  assert.equal(validateCustomSnooze('2026-12-22', '', now).ok, false);
  assert.equal(validateCustomSnooze('2026/12/22', '10:30', now).ok, false);
  assert.equal(validateCustomSnooze('2026-12-22', '25:00', now).ok, false);
  assert.equal(validateCustomSnooze('2026-02-30', '10:30', now).ok, false);

  const past = validateCustomSnooze('2026-12-22', '09:59', now);
  assert.equal(past.ok, false);
  assert.match(past.error ?? '', /晚于当前时间/);
  assert.equal(validateCustomSnooze('2026-12-22', '10:00', now).ok, false);

  const boundary = validateCustomSnooze('2026-12-22', '10:01', now);
  assert.equal(boundary.ok, true);
  assert.equal(boundary.until, formatRFC3339UTC(new Date(2026, 11, 22, 10, 1, 0, 0)));

  const later = validateCustomSnooze('2026-12-22', '10:02', now);
  assert.equal(later.ok, true);
  assert.equal(later.until, formatRFC3339UTC(new Date(2026, 11, 22, 10, 2, 0, 0)));

  const nextYear = validateCustomSnooze('2027-01-01', '09:00', now);
  assert.equal(nextYear.ok, true);
  assert.equal(nextYear.until, formatRFC3339UTC(new Date(2027, 0, 1, 9, 0, 0, 0)));
});
