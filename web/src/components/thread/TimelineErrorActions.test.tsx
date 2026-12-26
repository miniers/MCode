// 自动重试由宿主执行：验证界面只按下发的进度显示倒计时，并且进度清掉后不残留。
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../../context/RemoteContext';
import { mergeThreadSummary } from '../../context/remoteGuards';
import { LanguageProvider } from '../../i18n/LanguageProvider';
import type { RemoteThreadSummary } from '../../types/contract';
import { TimelineErrorActions, type TimelineErrorActionsProps } from './TimelineErrorActions';

function assert(condition: boolean, message: string): void {
  if (!condition) throw new Error(message);
}

function render(props: Partial<TimelineErrorActionsProps>): string {
  return renderToStaticMarkup(
    <RemoteProvider>
      <LanguageProvider lang="zh-Hans">
        <TimelineErrorActions
          message={{ id: 'e1', role: 'assistant', kind: 'error', text: 'You hit your usage limit' } as TimelineErrorActionsProps['message']}
          isLast
          isRunning={false}
          onContinue={() => {}}
          threadID="t1"
          {...props}
        />
      </LanguageProvider>
    </RemoteProvider>
  );
}

const waiting = { messageID: 'e1', attempt: 2, maxAttempts: 5, nextAt: new Date(Date.now() + 60_000).toISOString() };
assert(render({ autoRetry: waiting }).includes('取消自动重试'), '宿主安排了重试时应显示取消按钮');
const manual = render({});
assert(manual.includes('继续') && !manual.includes('取消自动重试'), '额度耗尽且宿主没安排重试时只给手动继续');
assert(!render({ autoRetry: { ...waiting, nextAt: undefined } }).includes('取消自动重试'), '次数用完后不应再有倒计时');
assert(render({ isLast: false }) === '', '不是最新一条且没有重试时不显示');

const base = { id: 't1', title: '会话' } as RemoteThreadSummary;
for (const keepListOrder of [true, false]) {
  const merged = mergeThreadSummary({ ...base, autoRetry: waiting }, base, keepListOrder);
  assert(merged.autoRetry === undefined, '宿主省略 autoRetry 时不应保留旧进度');
}
