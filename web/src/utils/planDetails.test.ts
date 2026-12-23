// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import { planChecklist, planTaskText, splitPlanDetails } from './planDetails';

// 1. 正常拆分并 trim 首尾空白
assert.deepEqual(
  splitPlanDetails('\n## 方案\n\n步骤一\n\n  ## 执行细节  \n\n细节 A\n细节 B\n\n'),
  {
    summary: '## 方案\n\n步骤一',
    details: '细节 A\n细节 B'
  }
);

// 2. 没有该标题时原样返回
const withoutDetails = '## 方案\n\n只有摘要\n';
assert.deepEqual(splitPlanDetails(withoutDetails), {
  summary: withoutDetails,
  details: ''
});

// 3. 标题只出现在 ``` 或 ~~~ 代码围栏内时不拆分
const onlyInBacktickFence = [
  '## 方案',
  '```markdown',
  '## 执行细节',
  '围栏内内容',
  '```',
  '正文继续'
].join('\n');
assert.deepEqual(splitPlanDetails(onlyInBacktickFence), {
  summary: onlyInBacktickFence,
  details: ''
});

const onlyInTildeFence = [
  '## 方案',
  '~~~md',
  '## 执行细节',
  '~~~',
  '正文继续'
].join('\n');
assert.deepEqual(splitPlanDetails(onlyInTildeFence), {
  summary: onlyInTildeFence,
  details: ''
});

// 4. 围栏内先出现一次，围栏外再出现时按围栏外第一行拆分
const fenceThenReal = [
  '## 方案',
  '```md',
  '## 执行细节',
  '```',
  '## 执行细节',
  '真实细节'
].join('\n');
assert.deepEqual(splitPlanDetails(fenceThenReal), {
  summary: '## 方案\n```md\n## 执行细节\n```',
  details: '真实细节'
});

// 5. \r\n 换行规范化后拆分
assert.deepEqual(
  splitPlanDetails('## 方案\r\n\r\n摘要内容\r\n## 执行细节\r\n细节第一行\r\n细节第二行\r\n'),
  {
    summary: '## 方案\n\n摘要内容',
    details: '细节第一行\n细节第二行'
  }
);

// 6. 英文标题正常拆分，围栏内不拆分，大小写不匹配不拆分
assert.deepEqual(
  splitPlanDetails('\n## Overview\n\nStep 1\n\n  ## Implementation details  \n\nDetail A\nDetail B\n\n'),
  {
    summary: '## Overview\n\nStep 1',
    details: 'Detail A\nDetail B'
  }
);

const englishInFence = [
  '## Overview',
  '```markdown',
  '## Implementation details',
  'In fence',
  '```',
  '~~~md',
  '## Implementation details',
  '~~~',
  'Continue'
].join('\n');
assert.deepEqual(splitPlanDetails(englishInFence), {
  summary: englishInFence,
  details: ''
});

const englishWrongCase = '## Overview\n\n## implementation details\n\nDetail A\n';
assert.deepEqual(splitPlanDetails(englishWrongCase), {
  summary: englishWrongCase,
  details: ''
});

// 与桌面端 TestPlanChecklist 用同一份样例，两端必须得出同样的可选项与正文。
const checklistPlan =
  '# 标题\n\n- [x] 改文案\n- [x] 改图标\r\n- [ ] 手动验证\n  - [x] 子项\n\n```\n- [x] 示例\n```\n\n## 执行细节\n- [x] 改 a.go';
assert.deepEqual(planChecklist(checklistPlan, ['改图标']), {
  text: '# 标题\n\n- [x] 改文案\n- [ ] 改图标\n- 手动验证\n  - 子项\n\n```\n- [x] 示例\n```\n\n## 执行细节\n- 改 a.go',
  items: ['改文案', '改图标']
});
const nativePlan = '- [ ] 第一步\n- [ ] 第二步';
assert.deepEqual(planChecklist(nativePlan, []), { text: nativePlan, items: [] });
assert.equal(planTaskText('- [ ] 改图标'), '改图标');
