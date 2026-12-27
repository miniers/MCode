// web/ 没有测试运行器，顶层直接断言，失败时 throw。
import { SCROLL_IDLE_MS, trackScrollIdle } from './scrollIdle';

function assert(condition: boolean, message: string): void {
  if (!condition) throw new Error(message);
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

function touchEvent(type: string, touches: number): Event {
  return Object.assign(new Event(type), { touches: { length: touches } });
}

async function isIdle(promise: Promise<void>): Promise<boolean> {
  let done = false;
  void promise.then(() => { done = true; });
  await wait(0);
  return done;
}

const target = new EventTarget();
const tracker = trackScrollIdle(target as unknown as HTMLElement);

assert(await isIdle(tracker.whenIdle()), '没有滚动时立即兑现');

target.dispatchEvent(new Event('scroll'));
const afterScroll = tracker.whenIdle();
assert(!(await isIdle(afterScroll)), '滚动中要等待');
await wait(SCROLL_IDLE_MS + 40);
assert(await isIdle(afterScroll), '滚动停下后兑现');

target.dispatchEvent(touchEvent('touchstart', 1));
const held = tracker.whenIdle();
target.dispatchEvent(new Event('scroll'));
await wait(SCROLL_IDLE_MS + 40);
assert(!(await isIdle(held)), '手指按着不动时不算停下');
target.dispatchEvent(touchEvent('touchend', 0));
await wait(SCROLL_IDLE_MS + 40);
assert(await isIdle(held), '松手且停下后兑现');

target.dispatchEvent(new Event('scroll'));
const disposed = tracker.whenIdle();
tracker.dispose();
assert(await isIdle(disposed), 'dispose 时不留下悬挂的等待');

export {};
