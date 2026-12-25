export interface ToolIntent {
  verb: string;
  summary: string;
  target?: string;
}

function tryParseJSON(raw: string): Record<string, unknown> {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>;
    }
  } catch {
    // ignore malformed json
  }
  return {};
}

function strVal(obj: Record<string, unknown>, ...keys: string[]): string {
  for (const k of keys) {
    const v = obj[k];
    if (typeof v === 'string' && v.trim()) return v.trim();
  }
  return '';
}

function truncateMiddle(s: string, max = 72): string {
  if (s.length <= max) return s;
  return s.slice(0, max - 1) + '…';
}

/**
 * 将原始工具名与 JSON 参数转译为可读的中文意图摘要与核心目标。
 */
export function formatToolIntent(name: string, rawArgs: string): ToolIntent {
  const args = tryParseJSON(rawArgs);
  const path = strVal(args, 'path', 'file_path', 'relative_path', 'dir', 'root_path');
  const cmd = strVal(args, 'command', 'cmd');

  switch (name) {
    case 'run_command':
    case 'exec_command':
      return {
        verb: '运行命令',
        summary: '在终端执行命令',
        target: cmd ? truncateMiddle(cmd, 80) : undefined,
      };
    case 'write_file':
      return {
        verb: '写入文件',
        summary: '创建或覆盖写入文件',
        target: path || undefined,
      };
    case 'edit_file':
      return {
        verb: '修改文件',
        summary: '编辑修改文件内容',
        target: path || undefined,
      };
    case 'read_file':
      return {
        verb: '读取文件',
        summary: '读取本地文件内容',
        target: path || undefined,
      };
    case 'delete_file':
    case 'remove_file':
      return {
        verb: '删除文件',
        summary: '删除本地文件或目录',
        target: path || undefined,
      };
    case 'pc_app_control': {
      const action = strVal(args, 'action');
      const app = strVal(args, 'app', 'target', 'process', 'title');
      const actionMap: Record<string, string> = {
        launch: '启动应用',
        focus: '聚焦窗口',
        close: '关闭应用',
        list: '列出运行应用',
        arrange: '调整窗口布局',
      };
      const verb = actionMap[action] || '操作应用';
      return {
        verb,
        summary: app ? `${verb}「${app}」` : verb,
        target: app || undefined,
      };
    }
    case 'pc_system_control': {
      const action = strVal(args, 'action');
      const sysMap: Record<string, string> = {
        mute: '切换系统静音',
        volume_up: '调高系统音量',
        volume_down: '调低系统音量',
        lock: '锁定电脑屏幕',
        sleep: '使电脑进入睡眠',
        notify: '发送系统通知',
      };
      const summary = sysMap[action] || '执行系统控制';
      return { verb: '系统控制', summary, target: action || undefined };
    }
    case 'pc_screen_inspect':
      return {
        verb: '屏幕感知',
        summary:
          strVal(args, 'action') === 'capture'
            ? '截取当前主屏幕画面'
            : '获取当前前台活动窗口信息',
      };
    case 'pc_file_search':
      return {
        verb: '搜索文件',
        summary: '检索本地文件或文档内容',
        target: strVal(args, 'query') || undefined,
      };
    case 'pc_read_document':
      return {
        verb: '解析文档',
        summary: '读取办公文档或 PDF 内容',
        target: path || undefined,
      };
    case 'pc_scene_macro':
      return {
        verb: '运行场景',
        summary: '执行桌面场景宏',
        target: strVal(args, 'name', 'id', 'action') || undefined,
      };
    case 'manage_todo':
      return {
        verb: '管理待办',
        summary: '创建或更新个人待办与提醒',
        target: strVal(args, 'title', 'id', 'action') || undefined,
      };
    case 'manage_personal_memory':
      return {
        verb: '个人记忆',
        summary: '更新本地长期个人记忆',
        target: truncateMiddle(strVal(args, 'content', 'id', 'action'), 60) || undefined,
      };
    case 'search_clipboard_history':
      return {
        verb: '检索剪贴板',
        summary: '查找历史剪贴板记录',
        target: strVal(args, 'query') || undefined,
      };
    case 'search_personal_knowledge':
      return {
        verb: '检索知识库',
        summary: '全文检索本地个人知识库',
        target: strVal(args, 'query') || undefined,
      };
    case 'write_personal_note':
      return {
        verb: '写入笔记',
        summary: '保存 Markdown 笔记到本地知识库',
        target: strVal(args, 'relative_path') || undefined,
      };
    default: {
      const firstVal =
        path ||
        cmd ||
        strVal(args, 'query', 'url', 'title', 'name', 'id', 'action');
      return {
        verb: name,
        summary: `调用工具 ${name}`,
        target: firstVal ? truncateMiddle(firstVal, 72) : undefined,
      };
    }
  }
}
