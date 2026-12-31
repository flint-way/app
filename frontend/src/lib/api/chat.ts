// 对话流/HITL 审批/反问/铃铛/主人模式。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import { wailsStartChatStream, wailsStopChatStream, wailsUploadFiles } from '../wails';
import { parseApiBody } from '../apiError';
import { fileToBase64 } from './request';
import type {
  ApprovalRecord,
  Attachment,
  BellResponse,
  InterviewResponse,
  PermissionMode,
} from '../types';

export const chatApi = {
  // Permissions
  setPermissions: (body: {
    mode?: PermissionMode;
    clear_session_allowed?: boolean;
    grant_fast_l1?: boolean;
  }) =>
    request<{
      mode: PermissionMode;
      fast_l1_granted?: boolean;
      session_allowed?: string[];
    }>('POST', '/api/permissions', body),
  // Chat & HITL
  queueFollowUp: (message: string, attachments: Attachment[]) =>
    request<{ queued: number; steered?: boolean }>('POST', '/api/chat/queue', { message, attachments, mode: 'followup' }),
  clearQueue: () => request('DELETE', '/api/chat/queue'),
  submitConfirm: (payload: {
    confirm_id: string;
    approved: boolean;
    reason?: string;
    always_allow?: boolean;
    fast_allow?: boolean;
  }) =>
    request<{
      session_allowed?: string[];
      fast_l1_granted?: boolean;
      fast_l1_applied?: boolean;
      approval_history?: ApprovalRecord[];
    }>('POST', '/api/confirm', payload),
  submitAskUser: (ask_id: string, answers: Record<string, string>) =>
    request('POST', '/api/ask_user', { ask_id, answers }),
  submitPlanApproval: (plan_id: string, approved: boolean, feedback: string) =>
    request('POST', '/api/plan/approve', { plan_id, approved, feedback }),
  startChatStream: (message: string, attachments: Attachment[]) =>
    wailsStartChatStream(message, attachments),
  stopChatStream: () => wailsStopChatStream(),
  // pc_screen_inspect 截屏结果一键入对话附件（后端只认临时目录截屏文件）
  screenAttachment: (path: string) =>
    request<{ ok: boolean; attachment: Attachment }>('POST', '/api/screen/attachment', { path }),
  uploadFiles: async (files: File[]): Promise<{ files: Attachment[] }> => {
    const payload = await Promise.all(
      files.map(async (f) => ({
        name: f.name,
        mime: f.type || '',
        base64: await fileToBase64(f),
      }))
    );
    const raw = await wailsUploadFiles(payload);
    return parseApiBody<{ files: Attachment[] }>(raw);
  },
  // 自动反问（interview）：发送前 assess 判断 direct/interview，
  // interview 时响应已带首问；answer/just-do-it/confirm 推进访谈。
  interviewAssess: (goal: string, sessionId?: string) =>
    request<InterviewResponse>('POST', '/api/interview/assess', { goal, session_id: sessionId || '' }),
  interviewStart: (goal: string, sessionId?: string) =>
    request<InterviewResponse>('POST', '/api/interview/start', { goal, session_id: sessionId || '' }),
  interviewAnswer: (interviewId: string, decisionId: string, value: string) =>
    request<InterviewResponse>('POST', '/api/interview/answer', { interview_id: interviewId, decision_id: decisionId, value }),
  interviewView: (interviewId: string) =>
    request<InterviewResponse>('POST', '/api/interview/view', { interview_id: interviewId }),
  interviewJustDoIt: (interviewId: string) =>
    request<InterviewResponse>('POST', '/api/interview/just-do-it', { interview_id: interviewId }),
  interviewConfirm: (interviewId: string, approved: boolean, feedback = '') =>
    request<InterviewResponse>('POST', '/api/interview/confirm', { interview_id: interviewId, approved, feedback }),
  // 铃铛：运行中任务 + 完成提醒（只展示，不做任务中心）
  getBell: () => request<BellResponse>('GET', '/api/bell'),
  cancelBellTask: (id: string) =>
    request<{ ok: boolean }>('POST', `/api/bell/tasks/${encodeURIComponent(id)}/cancel`),
  markBellNoticesRead: (ids?: string[]) =>
    request<{ ok: boolean; unread?: number }>('POST', '/api/bell/notices/read', ids && ids.length ? { ids } : { all: true }),
  // Master Mode & Preempt
  getMasterMode: () => request<{ master_mode: boolean }>('GET', '/api/master'),
  setMasterMode: (enabled: boolean) =>
    request<{ ok: boolean; master_mode: boolean }>('POST', '/api/master', { enabled }),
  preemptChat: (message: string, attachments?: Attachment[]) =>
    request<{ ok: boolean; preempted: boolean; id: string; mode: string; queued: number }>('POST', '/api/chat/preempt', { message, attachments }),
  // presenter 投影全量对账（启动/ Patch 跳号时；重启恢复结局从这里读）
  getPresenterView: () =>
    request<import('../presenter').PresenterViewsPayload>('GET', '/api/presenter/view'),
};
