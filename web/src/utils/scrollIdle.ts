// 判断滚动容器是否已经停下：没有手指按着，且最近一段时间没有滚动（含惯性与回弹）。

/** 比虚拟列表判定滚动结束的 150ms 略长，保证停下时它也已经收尾。 */
export const SCROLL_IDLE_MS = 200;

export interface ScrollIdleTracker {
  /** 停下后兑现；已经停下时立即兑现。dispose 时也会兑现，避免调用方一直等着。 */
  whenIdle: () => Promise<void>;
  dispose: () => void;
}

export function trackScrollIdle(element: HTMLElement): ScrollIdleTracker {
  let touching = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let waiters: Array<() => void> = [];

  const settle = () => {
    timer = null;
    if (touching) return;
    const ready = waiters;
    waiters = [];
    ready.forEach((resolve) => resolve());
  };
  const restart = () => {
    if (timer !== null) clearTimeout(timer);
    timer = setTimeout(settle, SCROLL_IDLE_MS);
  };
  const onTouchStart = (event: TouchEvent) => {
    touching = true;
    // 按住的条目可能被虚拟列表卸载，之后 touchend 只发给它自己、不再冒泡，所以直接挂在目标上。
    const target = event.target ?? element;
    const onTouchEnd = (end: Event) => {
      target.removeEventListener('touchend', onTouchEnd);
      target.removeEventListener('touchcancel', onTouchEnd);
      touching = ((end as TouchEvent).touches?.length ?? 0) > 0;
      restart();
    };
    target.addEventListener('touchend', onTouchEnd);
    target.addEventListener('touchcancel', onTouchEnd);
  };
  element.addEventListener('touchstart', onTouchStart, { passive: true });
  element.addEventListener('scroll', restart, { passive: true });

  return {
    whenIdle: () =>
      !touching && timer === null
        ? Promise.resolve()
        : new Promise((resolve) => waiters.push(resolve)),
    dispose: () => {
      element.removeEventListener('touchstart', onTouchStart);
      element.removeEventListener('scroll', restart);
      if (timer !== null) clearTimeout(timer);
      touching = false;
      settle();
    }
  };
}
