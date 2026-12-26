import fc from 'fast-check';
import { threadListTargetIndex } from './threadListKeys';
import { questionShortcut } from './requestKeys';
import { CONNECTION_NOTICE_DELAY_MS, connectionNoticeText } from './connectionNotice';

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

// F09 / F10 / F11: 列表键盘导航、请求快捷键与断网横幅纯守卫不变量
fc.assert(
  fc.property(
    fc.integer({ min: 0, max: 50 }),
    fc.integer({ min: -2, max: 55 }),
    fc.constantFrom('ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter'),
    (count, index, key) => {
      const next = threadListTargetIndex(key, index, count);
      if (count <= 0 || index < 0 || index >= count || key === 'Enter') {
        assert(next === null, '无效输入或非导航键必须返回 null');
      } else {
        assert(next !== null && next >= 0 && next < count, '导航目标下标必须夹在 [0, count)');
      }
    }
  ),
  { numRuns: 50 }
);

fc.assert(
  fc.property(
    fc.constantFrom('1', '5', '9', '0', 'a'),
    fc.boolean(),
    fc.boolean(),
    fc.boolean(),
    fc.integer({ min: 0, max: 10 }),
    (key, mod, composing, editable, optionCount) => {
      const idx = questionShortcut(
        { key, ctrlKey: mod, metaKey: false, altKey: false },
        composing,
        editable,
        optionCount
      );
      if (mod || composing || editable || key === '0' || key === 'a') {
        assert(idx === null, '存在修饰键/输入法合成/可编辑区/非 1..9 时不得触发数字快捷键');
      } else if (idx !== null) {
        assert(idx >= 0 && idx < optionCount, '触发快捷键索引必须小于 optionCount');
      }
    }
  ),
  { numRuns: 50 }
);

fc.assert(
  fc.property(
    fc.constantFrom('connected', 'reconnecting', 'disconnected'),
    fc.boolean(),
    fc.option(fc.integer({ min: 1_700_000_000_000, max: 1_800_000_000_000 }), { nil: null }),
    fc.integer({ min: 0, max: 10_000 }),
    (state, online, since, delta) => {
      const now = (since ?? 1_700_000_000_000) + delta;
      const msgText = connectionNoticeText(state, online, since, since, now);
      if (state === 'connected' || since === null || delta < CONNECTION_NOTICE_DELAY_MS) {
        assert(msgText === null, '已连接或未超静默延迟时不得展示断网横幅');
      } else {
        assert(typeof msgText === 'string' && msgText.length > 0, '超时断线状态必须生成提示文本');
      }
    }
  ),
  { numRuns: 40 }
);
