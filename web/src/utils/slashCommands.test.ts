// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import type { RemoteCommand } from '../types/contract';
import type { RemoteSkillSummary } from '../types/generated';
import { artifactDraft, commandToSuggestion, deleteCompletionToken, extractTriggerQuery, fileSearchScope, filterSkillSummaries, filterSlashCommands, rebaseCompletionTokens } from './slashCommands';

const commands: RemoteCommand[] = [
  { name: 'compact', kind: 'builtin', isBuiltIn: true, detail: '' },
  { name: 'model', kind: 'builtin', isBuiltIn: true, detail: '' },
  { name: 'open-artifact', kind: 'command', isBuiltIn: false, detail: '创建交付物' }
];
const ordered = filterSlashCommands(commands, '', ['compact']);
assert.deepEqual(ordered.map((command) => command.name), ['open-artifact', 'model', 'compact']);
assert.equal(commandToSuggestion(ordered[1], true).group, '本地操作');
assert.equal(commandToSuggestion(ordered[2], true).hint, '[保留重点]');
assert.equal(filterSlashCommands(commands, '交付物', [])[0]?.name, 'open-artifact');
assert.deepEqual(artifactDraft('/open-artifact slides 产品汇报', [{ id: 'slides', name: 'Slides' }]), {
  prefix: '/open-artifact slides ',
  label: '幻灯片'
});
assert.equal(artifactDraft('/open-artifact unknown 描述', [{ id: 'slides', name: 'Slides' }]), null);
assert.deepEqual(fileSearchScope('src/components/Picker'), { path: 'src/components', query: 'Picker' });
assert.deepEqual(fileSearchScope('src/'), { path: 'src', query: '' });

const before = '@src/file.go @src/file.go 尾部';
const after = '前 ' + before;
const selected = [{ start: 0, end: '@src/file.go'.length }];
const shifted = rebaseCompletionTokens(before, after, selected);
assert.deepEqual(deleteCompletionToken(after, shifted[0].end + 1, 'Backspace', shifted), {
  text: '前 @src/file.go 尾部', caret: 2
});
assert.equal(deleteCompletionToken(after, after.lastIndexOf('@'), 'Delete', shifted), null);
assert.deepEqual(rebaseCompletionTokens(before, before.replace('file.go', 'fil.go'), selected), []);

// `$` 触发与跨 Agent 技能候选过滤
assert.deepEqual(extractTriggerQuery('$', 1, '$'), { trigger: '$', query: '', startIndex: 0, endIndex: 1 });
assert.deepEqual(extractTriggerQuery('帮我用 $pon', 8, '$'), { trigger: '$', query: 'pon', startIndex: 4, endIndex: 8 });
assert.equal(extractTriggerQuery('价格100$', 6, '$'), null);

const skillSummaries: RemoteSkillSummary[] = [
  { name: 'ponytail', description: '全局版本', agent: 'codex', scope: 'global', disabled: false },
  { name: 'ponytail', description: '项目版本', agent: 'claude', scope: 'project', disabled: false },
  { name: 'my skill', description: '包含空格的技能', agent: 'antigravity', scope: 'global', disabled: false },
  { name: 'audit-helper', description: '用于 ponytail 审查', agent: 'gemini', scope: 'global', disabled: false },
  { name: 'disabled-skill', description: '已停用', agent: 'claude', scope: 'global', disabled: true }
];
const allSkills = filterSkillSummaries(skillSummaries, '');
assert.deepEqual(allSkills.map((item) => item.title), ['$audit-helper', '$my skill', '$ponytail']);
assert.equal(allSkills.find((item) => item.title === '$ponytail')?.detail, '项目版本');
assert.equal(allSkills.find((item) => item.title === '$my skill')?.insertText, '$my-skill ');
// 匹配优先级：名称前缀 > 描述包含
assert.deepEqual(filterSkillSummaries(skillSummaries, 'ponytail').map((item) => item.title), ['$ponytail', '$audit-helper']);
