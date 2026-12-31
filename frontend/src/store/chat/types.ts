import type React from 'react';
import type { StepMeta } from '@/lib/taskSteps';
import type {
  AskUserPayload,
  ApprovalRecord,
  Attachment,
  ChatEntry,
  ConfirmPayload,
  DryRunEventData,
  InterviewState,
  LiveStep,
  PlanApprovalPayload,
} from '@/lib/types';

/**
 * chatStore 按域拆 slice：每个 slice 有独立 Context（见 ../chatStore），
 * 组件只订阅自己需要的域，流式 chunk 更新 entries 时不再连带
 * 审批卡/反问卡/铃铛等低频组件全量重渲染。
 * ChatContextValue 为四域交集，保持旧 useChatStore() 对外 API 不变。
 */

/** 对话流域：条目/生成状态/排队/步骤/附件/发送。 */
export interface StreamSlice {
  entries: ChatEntry[];
  busy: boolean;
  masterMode: boolean;
  toggleMasterMode: (next?: boolean) => Promise<void>;
  captureScreenshot: () => Promise<void>;
  queuedCount: number;
  /** 本轮结束仍未消费、被 core 保留等续跑的排队数（queue_deferred）。 */
  queuedDeferred: number;
  steered: boolean;
  liveSteps: LiveStep[];
  /** 每步起止时刻与思考文本归属（app 层聚合，喂给右栏「任务」） */
  stepMeta: Record<number, StepMeta>;
  lastDryRun: DryRunEventData | null;
  attachments: Attachment[];
  setAttachments: React.Dispatch<React.SetStateAction<Attachment[]>>;
  uploadFiles: (files: File[]) => Promise<void>;
  pickAttachments: () => Promise<void>;
  sendMessage: (overrideText?: string) => Promise<void>;
  /** 原地重试：复用失败条目同一会话重跑，不新建对话/用户气泡。 */
  retryMessage: (entryId: string, prompt: string, turnIndex?: number) => Promise<void>;
  stopStreaming: () => void;
  clearQueue: () => Promise<void>;
  rollbackToTurn: (turnIndex: number) => Promise<boolean>;
}

/** 审批域：工具确认/交互提问/计划审批三队列 + 历史。 */
export interface ApprovalSlice {
  pendingConfirm: ConfirmPayload | null;
  /** 排队中的工具审批总数（含当前这个），停靠卡显示「还有 N 个待确认」 */
  confirmQueueCount: number;
  submitConfirm: (
    approved: boolean,
    alwaysAllow?: boolean,
    fastAllow?: boolean,
    reason?: string
  ) => Promise<boolean>;
  pendingAsk: AskUserPayload | null;
  /** 排队中的交互提问总数（含当前这个） */
  askQueueCount: number;
  /** 返回是否提交成功（卡片据此清草稿缓存；失败卡片已恢复可重试） */
  submitAsk: (answers: Record<string, string>) => Promise<boolean>;
  pendingPlan: PlanApprovalPayload | null;
  planQueueCount: number;
  submitPlan: (approved: boolean, feedback: string) => Promise<boolean>;
  approvalHistory: ApprovalRecord[];
}

/** 反问域：后台静默评估（无 UI 状态）+ 访谈卡片。 */
export interface InterviewSlice {
  interview: InterviewState | null;
  /** 放弃访谈并把原目标直接发送（计划生成失败等逃生口） */
  abandonInterviewAndSend: () => Promise<void>;
  answerInterview: (value: string) => Promise<void>;
  justDoItInterview: () => Promise<void>;
  confirmInterviewPlan: (approved: boolean, feedback?: string) => Promise<void>;
  dismissInterview: () => void;
}

export interface NoticeInput {
  id: string;
  title: string;
  body?: string;
  source_conversation_id?: string;
  session_id?: string;
  project_id?: string;
  prompt?: string;
}

/** 提醒域：铃铛/桌宠/主动消息路由。 */
export interface NoticeSlice {
  /** 铃铛/桌宠提醒点击路由：有源跳对应对话，无源新建对话自动发送分析 */
  openBellNotice: (notice: NoticeInput) => Promise<void>;
}

export type ChatContextValue = StreamSlice & ApprovalSlice & InterviewSlice & NoticeSlice;
