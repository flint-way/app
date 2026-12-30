import { useCallback, useEffect, useRef } from 'react';
import type { MutableRefObject } from 'react';
import { toast } from 'sonner';
import { api } from '@/lib/api';
import { onWailsEvent } from '@/lib/wails';
import { describeDryRunPhase } from '../helpers';
import { decideNoticeRoute } from '../noticeRouting';
import type { UIContextValue } from '../uiStore';
import type { WorkbenchContextValue } from '../workbenchStore';
import type { StreamSliceInternal } from './streamSlice';
import type {
  ChatEntry,
  CostEventData,
  DryRunEventData,
  ProactiveMessageData,
} from '@/lib/types';

const PROACTIVE_SEEN_STORAGE_KEY = 'flintway_proactive_seen_ids';

/** 事件时间归一化：ISO 字符串 / epoch 秒 / epoch 毫秒 -> 毫秒。 */
function normalizeTsMs(value: unknown): number {
  if (typeof value === 'number' && value > 0) return value < 1e12 ? value * 1000 : value;
  if (typeof value === 'string' && value) {
    const t = Date.parse(value);
    if (!Number.isNaN(t)) return t;
    const n = Number(value);
    if (n > 0) return n < 1e12 ? n * 1000 : n;
  }
  return Date.now();
}

export interface NoticeSliceDeps
  extends Pick<
      WorkbenchContextValue,
      | 'switchSession'
      | 'createSession'
      | 'loadChanges'
      | 'loadFileTree'
      | 'loadWorkspaceFiles'
      | 'changeWorkspace'
      | 'refreshMetrics'
    >,
    Pick<UIContextValue, 'setActiveView' | 'insertIntoComposer'> {
  dispatchSend: StreamSliceInternal['dispatchSend'];
  setEntries: StreamSliceInternal['setEntries'];
  setLastDryRun: StreamSliceInternal['setLastDryRun'];
  currentSessionIdRef: MutableRefObject<string>;
  proactiveSeenRef: MutableRefObject<Set<string>>;
  proactiveBufferRef: MutableRefObject<Map<string, ProactiveMessageData[]>>;
}

/**
 * 提醒域 slice：铃铛/桌宠点击路由、主动消息进对话流、
 * native:* 通知（预演/成本/文件拖放）进对话流与 toast。
 */
export function useNoticeSlice(deps: NoticeSliceDeps) {
  const {
    dispatchSend,
    setEntries,
    setLastDryRun,
    currentSessionIdRef,
    proactiveSeenRef,
    proactiveBufferRef,
    switchSession,
    createSession,
    loadChanges,
    loadFileTree,
    loadWorkspaceFiles,
    changeWorkspace,
    refreshMetrics,
    setActiveView,
    insertIntoComposer,
  } = deps;

  // 提醒打开去重：同一提醒重复点击（铃铛连点/桌宠连点/两处同时点）
  // 只执行一次，后续点击等同一次结果；已建分析对话由后端 dedup_key
  // 复用跳转，不重复建会话、不重复发送。
  const openNoticeInFlightRef = useRef<Map<string, Promise<void>>>(new Map());

  const openBellNotice = useCallback(
    (notice: {
      id: string;
      title: string;
      body?: string;
      source_conversation_id?: string;
      session_id?: string;
      project_id?: string;
      prompt?: string;
    }): Promise<void> => {
      const inFlight = openNoticeInFlightRef.current.get(notice.id);
      if (inFlight) return inFlight;
      const task = (async () => {
        void api.markBellNoticesRead([notice.id]).catch(() => {});
        setActiveView('chat');
        const source = notice.source_conversation_id || notice.session_id || '';
        // 源对话存在性判定：列表查不到时不误判删除（known=null 按切换走，
        // 切换失败再复查降级）。
        let known: Set<string> | null = null;
        if (source && source !== currentSessionIdRef.current) {
          try {
            const data = await api.listSessions();
            known = new Set((data.sessions || []).map((s) => s.id));
            if (data.current) known.add(data.current);
          } catch {
            known = null;
          }
        }
        const route = decideNoticeRoute({
          sourceId: source,
          currentSessionId: currentSessionIdRef.current,
          knownSessionIds: known,
        });
        if (route === 'current') return;
        if (route === 'switch') {
          const ok = await switchSession(source, { quietError: true });
          if (ok) return;
          // 切换失败复查：源对话刚被删则降级新建，其它失败明确提示。
          let stillKnown = true;
          try {
            const data = await api.listSessions();
            stillKnown =
              (data.sessions || []).some((s) => s.id === source) || data.current === source;
          } catch {
            stillKnown = true;
          }
          if (stillKnown) {
            toast.error('打开提醒对话失败：当前可能有任务正在执行，请稍后重试');
            return;
          }
          toast.warning('原对话已删除，已新建对话继续分析这条提醒');
        } else if (route === 'create-source-deleted') {
          toast.warning('原对话已删除，已新建对话继续分析这条提醒');
        }
        // 无源全局 / 源已删除降级：新建对话（dedup_key=提醒 id，
        // 重复点击复用已建对话），首次才自动发送分析指令。
        const title = (notice.title || '主动提醒').replace(/^Flintway\s*/, '').slice(0, 40);
        const created = await createSession(title, notice.project_id || undefined, notice.id);
        if (!created || created.existing) return;
        const prompt =
          notice.prompt ||
          `系统主动提醒：${notice.title}${notice.body ? '\n' + notice.body : ''}\n\n请分析这条提醒：说明原因和影响，并给出可执行的处理建议；需要我确认的先问我。`;
        await dispatchSend(prompt);
      })();
      openNoticeInFlightRef.current.set(notice.id, task);
      void task.finally(() => {
        if (openNoticeInFlightRef.current.get(notice.id) === task) {
          openNoticeInFlightRef.current.delete(notice.id);
        }
      });
      return task;
    },
    [createSession, dispatchSend, setActiveView, switchSession]
  );

  /* ---------- 主动消息进对话流 + 桌宠唤起定位 ---------- */
  useEffect(() => {
    const insertProactive = (msg: ProactiveMessageData) => {
      if (!msg.id || proactiveSeenRef.current.has(msg.id)) return;
      proactiveSeenRef.current.add(msg.id);
      try {
        localStorage.setItem(
          PROACTIVE_SEEN_STORAGE_KEY,
          JSON.stringify(Array.from(proactiveSeenRef.current).slice(-200))
        );
      } catch {
        // ignore storage errors
      }
      const target = msg.source_conversation_id || msg.session_id || '';
      // 无源全局主动消息只进铃铛，绝不插进当前对话。
      if (!target) return;
      const list = proactiveBufferRef.current.get(target) || [];
      proactiveBufferRef.current.set(target, [...list, msg].slice(-50));
      if (target === currentSessionIdRef.current) {
        setEntries((prev) =>
          prev.some((e) => e.kind === 'proactive' && e.data.id === msg.id)
            ? prev
            : [...prev, { kind: 'proactive' as const, data: msg }]
        );
      }
    };

    const focusApprovalCard = () => {
      // 会话切换/渲染是异步的，分几次重试定位审批卡并闪烁高亮。
      // 优先停靠卡（常驻输入框上方，无需滚动）；没有时再滚到对话流内嵌卡。
      [80, 300, 700].forEach((delay) => {
        window.setTimeout(() => {
          const dock = document.querySelector('[data-approval-dock]');
          const el = dock ?? document.querySelector('[data-approval-card]');
          if (!el) return;
          if (!dock) el.scrollIntoView({ block: 'center', behavior: 'smooth' });
          el.classList.remove('fw-approval-flash');
          // 强制 reflow 以重启动画
          void (el as HTMLElement).offsetWidth;
          el.classList.add('fw-approval-flash');
          window.setTimeout(() => el.classList.remove('fw-approval-flash'), 2600);
        }, delay);
      });
    };

    const unsubs = [
      onWailsEvent<{
        id?: string;
        title?: string;
        body?: string;
        session_id?: string;
        source_conversation_id?: string;
        notice_id?: string;
        created_at?: string | number;
      }>('proactive:message', (payload) => {
        const at = normalizeTsMs(payload.created_at);
        insertProactive({
          id: String(payload.id || `proactive_${at}_${payload.title || ''}`),
          title: payload.title || '',
          body: payload.body || '',
          session_id: payload.session_id || undefined,
          source_conversation_id: payload.source_conversation_id || payload.session_id || undefined,
          notice_id: payload.notice_id || undefined,
          at,
        });
      }),
      onWailsEvent<{
        session_id?: string;
        kind?: string;
        notice_id?: string;
        source_deleted?: boolean;
      }>('app:navigate', (payload) => {
          setActiveView('chat');
          if (payload.notice_id) {
            // 桌宠气泡点击与铃铛一致：查提醒后按源路由（无源/源已
            // 删除开新对话分析，重复点击去重，见 openBellNotice）。
            void api
              .getBell()
              .then((bell) => {
                const notice = (bell.notices || []).find((n) => n.id === payload.notice_id);
                if (notice) return openBellNotice(notice);
                if (payload.source_deleted) {
                  toast.warning('原对话已删除，这条提醒已过期');
                  return undefined;
                }
                const sid = payload.session_id || '';
                if (sid && sid !== currentSessionIdRef.current) {
                  return switchSession(sid).then(() => undefined);
                }
                return undefined;
              })
              .catch(() => {});
          } else if (payload.source_deleted) {
            toast.warning('原对话已删除，无法跳转');
          } else {
            const sid = payload.session_id || '';
            if (sid && sid !== currentSessionIdRef.current) {
              void switchSession(sid);
            }
          }
          if (payload.kind === 'approval') focusApprovalCard();
        }
      ),
    ];
    return () => {
      unsubs.forEach((off) => off());
    };
  }, [openBellNotice, setActiveView, switchSession]);

  useEffect(() => {
    const unsubs = [
      onWailsEvent('native:fs_changed', () => {
        void loadChanges();
        void loadFileTree();
        void loadWorkspaceFiles();
      }),
      onWailsEvent<DryRunEventData>('native:dryrun', (payload) => {
        setLastDryRun(payload);
        const notice: ChatEntry = {
          kind: 'dryrun',
          data: {
            id: `dr_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
            event: payload,
            at: Date.now(),
          },
        };
        setEntries((prev) => [...prev, notice]);
        if (payload.phase === 'committing' || payload.phase === 'staged') {
          toast.message('预演：' + describeDryRunPhase(payload));
        } else if (payload.phase === 'committed' || (payload.phase === 'verify' && payload.verify?.ok)) {
          toast.success('预演提交已通过验证并写入');
        } else if (payload.phase === 'rollback') {
          toast.error(
            `预演提交验证失败，已回滚 ${payload.rollback_details?.length ?? 0} 个文件` +
              (payload.rollback_errors?.length ? `（${payload.rollback_errors.length} 项回滚出错）` : '')
          );
        } else if (payload.phase === 'verify' && !payload.verify?.ok) {
          toast.warning(
            '预演提交验证失败：' +
              (payload.verify?.err || payload.verify?.output?.slice(0, 120) || 'exit ' + payload.verify?.exit_code)
          );
        }
        void loadChanges();
        void loadFileTree();
      }),
      onWailsEvent<CostEventData>('native:cost', (c) => {
        if (c.phase === 'soft_limit') {
          toast.warning(`成本提醒：会话已用 $${c.session_cost.toFixed(4)}，超过软限 $${(c.soft_limit || 0).toFixed(4)}`);
        } else if (c.phase === 'hard_limit') {
          toast.error(`成本硬限：会话已用 $${c.session_cost.toFixed(4)} ≥ $${(c.hard_limit || 0).toFixed(4)}，下一轮将被拒绝`);
        } else if (c.phase === 'per_run') {
          toast.error(`本次 Run 成本超限：$${c.run_cost.toFixed(4)} ≥ $${(c.per_run_limit || 0).toFixed(4)}`);
        }
        if (c.unmapped) {
          toast.warning(`模型 ${c.model ?? ''} 无价目，成本按 0 计；请在 ~/.flintway/pricing.json 添加`);
        }
        void refreshMetrics();
      }),
      onWailsEvent<{ paths?: string[]; is_dir?: boolean; composer_refs?: string }>('native:file_drop', (data) => {
        const paths = data.paths || [];
        if (!paths.length) return;
        if (data.is_dir && paths.length === 1) {
          void changeWorkspace(paths[0]);
          return;
        }
        if (data.composer_refs) {
          insertIntoComposer(data.composer_refs);
          toast.success(`已零拷贝引用 ${paths.length} 个本地路径`);
        }
      }),
    ];
    return () => {
      unsubs.forEach((off) => off());
    };
  }, [loadChanges, loadFileTree, loadWorkspaceFiles, changeWorkspace, insertIntoComposer, refreshMetrics]);

  return { openBellNotice };
}

export type NoticeSliceInternal = ReturnType<typeof useNoticeSlice>;
