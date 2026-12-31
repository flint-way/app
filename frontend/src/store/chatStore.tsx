import React, { createContext, useCallback, useContext, useMemo, useRef } from 'react';
import { useUIStore } from './uiStore';
import { useWorkbenchStore } from './workbenchStore';
import { useStreamSlice } from './chat/streamSlice';
import { useApprovalSlice } from './chat/approvalSlice';
import { usePresenterSlice } from './chat/presenterSlice';
import { useInterviewSlice } from './chat/interviewSlice';
import { useNoticeSlice } from './chat/noticeSlice';
import { useChatStreamEvents } from './chat/streamEvents';
import type {
  ApprovalSlice,
  ChatContextValue,
  InterviewSlice,
  NoticeSlice,
  StreamSlice,
} from './chat/types';
import type { ProactiveMessageData } from '@/lib/types';
import { needsAssess } from '@/lib/interviewAssess';

export type {
  ApprovalSlice,
  ChatContextValue,
  InterviewSlice,
  NoticeInput,
  NoticeSlice,
  StreamSlice,
} from './chat/types';

/**
 * chatStore 组装层（阶段3 拆分）：
 * - 状态与逻辑按域拆到 ./chat/{stream,approval,interview,notice}Slice，
 *   chat:* 事件订阅在 ./chat/streamEvents；
 * - 每个 slice 独立 Context + useMemo 值：只订阅某域的组件
 *   （useChatApproval/useChatInterview/useChatNotice/useChatStream）
 *   不会因其它域变化重渲染——尤其流式 chunk 高频更新 entries 时，
 *   审批卡/反问卡/铃铛不再连带重渲染；
 * - useChatStore() 保留全量兼容 API，未迁移组件行为不变。
 */
const StreamContext = createContext<StreamSlice | null>(null);
const ApprovalContext = createContext<ApprovalSlice | null>(null);
const InterviewContext = createContext<InterviewSlice | null>(null);
const NoticeContext = createContext<NoticeSlice | null>(null);
const ChatContext = createContext<ChatContextValue | null>(null);

const PROACTIVE_SEEN_STORAGE_KEY = 'flintway_proactive_seen_ids';

export function ChatProvider({ children }: { children: React.ReactNode }) {
  const { insertIntoComposer, setActiveView, appSettings } = useUIStore();
  const wb = useWorkbenchStore();

  // 跨 slice 共享的 ref：当前会话镜像、主动消息去重/缓冲。
  const currentSessionIdRef = useRef('');
  currentSessionIdRef.current = wb.currentSessionId;
  const proactiveSeenRef = useRef<Set<string>>(
    (() => {
      try {
        return new Set(JSON.parse(localStorage.getItem(PROACTIVE_SEEN_STORAGE_KEY) || '[]') as string[]);
      } catch {
        return new Set<string>();
      }
    })()
  );
  const proactiveBufferRef = useRef<Map<string, ProactiveMessageData[]>>(new Map());

  const stream = useStreamSlice({
    caps: wb.caps,
    callNative: wb.callNative,
    currentSessionId: wb.currentSessionId,
    loadSessions: wb.loadSessions,
    registerChatBridge: wb.registerChatBridge,
    previewFile: wb.previewFile,
    appSettings,
    insertIntoComposer,
    proactiveBufferRef,
  });
  const presenter = usePresenterSlice();
  const approval = useApprovalSlice({
    presenter,
    setEntries: stream.setEntries,
    setSessionAllowed: wb.setSessionAllowed,
    setFastL1Granted: wb.setFastL1Granted,
    setPermissionModeState: wb.setPermissionModeState,
  });
  const interview = useInterviewSlice({
    dispatchSend: stream.dispatchSend,
    seedPlanSteps: stream.seedPlanSteps,
    currentSessionIdRef,
    addOptimisticUser: stream.addOptimisticUser,
    confirmOptimisticUser: stream.confirmOptimisticUser,
    removeOptimisticUser: stream.removeOptimisticUser,
  });
  const notice = useNoticeSlice({
    dispatchSend: stream.dispatchSend,
    setEntries: stream.setEntries,
    setLastDryRun: stream.setLastDryRun,
    currentSessionIdRef,
    proactiveSeenRef,
    proactiveBufferRef,
    switchSession: wb.switchSession,
    createSession: wb.createSession,
    loadChanges: wb.loadChanges,
    loadFileTree: wb.loadFileTree,
    loadWorkspaceFiles: wb.loadWorkspaceFiles,
    changeWorkspace: wb.changeWorkspace,
    refreshMetrics: wb.refreshMetrics,
    setActiveView,
    insertIntoComposer,
  });
  useChatStreamEvents({
    stream,
    presenter,
    loadChanges: wb.loadChanges,
    loadFileTree: wb.loadFileTree,
    loadSessions: wb.loadSessions,
    loadWorkspaceFiles: wb.loadWorkspaceFiles,
    setMetrics: wb.setMetrics,
    setContextTokens: wb.setContextTokens,
    setMaxContextTokens: wb.setMaxContextTokens,
  });

  const { dispatchSend } = stream;
  const { assessAndSend, cancelPendingAssess, hasActiveInterview } = interview;
  const attachmentsLength = stream.attachments.length;
  const streamBusy = stream.busy;
  const masterMode = stream.masterMode;
  const sendMessage = useCallback(
    async (overrideText?: string) => {
      const text = (overrideText ?? '').trim();
      // 发送不被评估阻塞：默认回车即真正发出。评估是模型调用，
      // 只对启发式判定明显模糊/高风险的任务触发（needsAssess），
      // 且主人模式下永不评估——抢占必须立即生效；在途评估被
      // 抢占作废（其消息不再发出），新消息直接真发/打断。
      if (masterMode && text) cancelPendingAssess();
      const autoInterview = appSettings?.agent.auto_interview !== false;
      if (
        autoInterview && text && attachmentsLength === 0 && !streamBusy &&
        !masterMode && !hasActiveInterview() && needsAssess(text)
      ) {
        await assessAndSend(text);
        return;
      }
      await dispatchSend(overrideText);
    },
    [appSettings, assessAndSend, attachmentsLength, cancelPendingAssess, dispatchSend, hasActiveInterview, masterMode, streamBusy]
  );

  const streamValue = useMemo<StreamSlice>(
    () => ({
      entries: stream.entries,
      busy: stream.busy,
      masterMode: stream.masterMode,
      toggleMasterMode: stream.toggleMasterMode,
      captureScreenshot: stream.captureScreenshot,
      queuedCount: stream.queuedCount,
      queuedDeferred: stream.queuedDeferred,
      steered: stream.steered,
      liveSteps: stream.liveSteps,
      stepMeta: stream.stepMeta,
      lastDryRun: stream.lastDryRun,
      attachments: stream.attachments,
      setAttachments: stream.setAttachments,
      uploadFiles: stream.uploadFiles,
      pickAttachments: stream.pickAttachments,
      sendMessage,
      retryMessage: stream.retryMessage,
      stopStreaming: stream.stopStreaming,
      clearQueue: stream.clearQueue,
      rollbackToTurn: stream.rollbackToTurn,
    }),
    [
      sendMessage,
      stream.attachments,
      stream.busy,
      stream.captureScreenshot,
      stream.clearQueue,
      stream.entries,
      stream.lastDryRun,
      stream.liveSteps,
      stream.masterMode,
      stream.pickAttachments,
      stream.queuedCount,
      stream.queuedDeferred,
      stream.retryMessage,
      stream.rollbackToTurn,
      stream.setAttachments,
      stream.steered,
      stream.stepMeta,
      stream.stopStreaming,
      stream.toggleMasterMode,
      stream.uploadFiles,
    ]
  );
  const approvalValue = useMemo<ApprovalSlice>(
    () => ({
      pendingConfirm: approval.pendingConfirm,
      confirmQueueCount: approval.confirmQueueCount,
      submitConfirm: approval.submitConfirm,
      pendingAsk: approval.pendingAsk,
      askQueueCount: approval.askQueueCount,
      submitAsk: approval.submitAsk,
      pendingPlan: approval.pendingPlan,
      planQueueCount: approval.planQueueCount,
      submitPlan: approval.submitPlan,
      approvalHistory: approval.approvalHistory,
    }),
    [
      approval.approvalHistory,
      approval.askQueueCount,
      approval.confirmQueueCount,
      approval.pendingAsk,
      approval.pendingConfirm,
      approval.pendingPlan,
      approval.planQueueCount,
      approval.submitAsk,
      approval.submitConfirm,
      approval.submitPlan,
    ]
  );
  const interviewValue = useMemo<InterviewSlice>(
    () => ({
      interview: interview.interview,
      abandonInterviewAndSend: interview.abandonInterviewAndSend,
      answerInterview: interview.answerInterview,
      justDoItInterview: interview.justDoItInterview,
      confirmInterviewPlan: interview.confirmInterviewPlan,
      dismissInterview: interview.dismissInterview,
    }),
    [
      interview.abandonInterviewAndSend,
      interview.answerInterview,
      interview.confirmInterviewPlan,
      interview.dismissInterview,
      interview.interview,
      interview.justDoItInterview,
    ]
  );
  const noticeValue = useMemo<NoticeSlice>(
    () => ({ openBellNotice: notice.openBellNotice }),
    [notice.openBellNotice]
  );
  const value = useMemo<ChatContextValue>(
    () => ({ ...streamValue, ...approvalValue, ...interviewValue, ...noticeValue }),
    [approvalValue, interviewValue, noticeValue, streamValue]
  );

  return (
    <StreamContext.Provider value={streamValue}>
      <ApprovalContext.Provider value={approvalValue}>
        <InterviewContext.Provider value={interviewValue}>
          <NoticeContext.Provider value={noticeValue}>
            <ChatContext.Provider value={value}>{children}</ChatContext.Provider>
          </NoticeContext.Provider>
        </InterviewContext.Provider>
      </ApprovalContext.Provider>
    </StreamContext.Provider>
  );
}

/** 全量兼容 Hook：任一域变化都会重渲染，新组件请优先用下方 slice Hook。 */
export function useChatStore(): ChatContextValue {
  const ctx = useContext(ChatContext);
  if (!ctx) throw new Error('useChatStore must be used within ChatProvider');
  return ctx;
}

export function useChatStream(): StreamSlice {
  const ctx = useContext(StreamContext);
  if (!ctx) throw new Error('useChatStream must be used within ChatProvider');
  return ctx;
}

export function useChatApproval(): ApprovalSlice {
  const ctx = useContext(ApprovalContext);
  if (!ctx) throw new Error('useChatApproval must be used within ChatProvider');
  return ctx;
}

export function useChatInterview(): InterviewSlice {
  const ctx = useContext(InterviewContext);
  if (!ctx) throw new Error('useChatInterview must be used within ChatProvider');
  return ctx;
}

export function useChatNotice(): NoticeSlice {
  const ctx = useContext(NoticeContext);
  if (!ctx) throw new Error('useChatNotice must be used within ChatProvider');
  return ctx;
}
