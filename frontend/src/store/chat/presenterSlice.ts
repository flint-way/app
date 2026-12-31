import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '@/lib/api';
import {
  applyPresenterEnvelope,
  applyPresenterViews,
  emptyPresenterState,
  type PresenterEnvelope,
  type PresenterState,
} from '@/lib/presenter';

/**
 * presenter 投影 slice：chat:presenter Patch 的唯一归约入口。
 * 审批 dock / 排队打断态 / 步骤树 / 错误卡都从这份投影派生
 * （见 lib/presenter 选择器），不再各写状态机。启动时全量
 * 对账（重启恢复的取消结局也从这里读到），Patch 跳号时
 * 重新对账，不猜测中间状态。
 */
export function usePresenterSlice() {
  const [state, setState] = useState<PresenterState>(emptyPresenterState);
  const stateRef = useRef(state);
  stateRef.current = state;

  const reconcile = useCallback(async () => {
    try {
      const payload = await api.getPresenterView();
      setState((prev) => {
        const next = applyPresenterViews(payload);
        // 对账期间可能已收到更新的 Patch：revision 更大的视图不回退。
        for (const [id, view] of Object.entries(prev.views)) {
          if ((next.views[id]?.revision ?? -1) < view.revision) {
            next.views[id] = view;
          }
        }
        next.contents = { ...next.contents, ...prev.contents };
        return next;
      });
    } catch {
      // 后端未就绪/旧版本无此接口：保持现有投影，Patch 仍可推进；
      // 失败不静默假装对账成功——下一次跳号会再试。
    }
  }, []);

  useEffect(() => {
    void reconcile();
  }, [reconcile]);

  /** 归约一个信封；返回归约前状态供调用方检测结局跃迁（过期提示等）。 */
  const onEnvelope = useCallback(
    (env: PresenterEnvelope): PresenterState => {
      const prev = stateRef.current;
      const { state: next, gap } = applyPresenterEnvelope(prev, env);
      if (next !== prev) {
        stateRef.current = next;
        setState(next);
      }
      if (gap) void reconcile();
      return prev;
    },
    [reconcile]
  );

  return useMemo(
    () => ({ state, stateRef, onEnvelope, reconcile }),
    [state, onEnvelope, reconcile]
  );
}

export type PresenterSliceInternal = ReturnType<typeof usePresenterSlice>;
