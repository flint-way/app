/**
 * API 入口（兼容层）：按域拆分到同目录各文件，这里合并为原 `api`
 * 对象并 re-export，调用方 `import { api } from '@/lib/api'` 不变。
 * 新代码也可直接 import 域对象（如 chatApi）缩小依赖面。
 */
import { systemApi } from './system';
import { mcpApi } from './mcp';
import { personalApi } from './personal';
import { automationApi } from './automation';
import { knowledgeApi } from './knowledge';
import { modelsApi } from './models';
import { sessionsApi } from './sessions';
import { chatApi } from './chat';
import { opsApi } from './ops';
import { voiceApi } from './voice';

export const api = {
  ...systemApi,
  ...mcpApi,
  ...personalApi,
  ...automationApi,
  ...knowledgeApi,
  ...modelsApi,
  ...sessionsApi,
  ...chatApi,
  ...opsApi,
  ...voiceApi,
};

export {
  systemApi,
  mcpApi,
  personalApi,
  automationApi,
  knowledgeApi,
  modelsApi,
  sessionsApi,
  chatApi,
  opsApi,
  voiceApi,
};
export { request, apiJSON } from './request';
export type { ApiError } from './request';
export type { CapabilityItem } from './system';
