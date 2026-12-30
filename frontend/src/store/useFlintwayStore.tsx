import React from 'react';
import { UIProvider, useUIStore } from './uiStore';
import { WorkbenchProvider, useWorkbenchStore } from './workbenchStore';
import { ChatProvider, useChatStore } from './chatStore';

export { UIProvider, useUIStore } from './uiStore';
export { WorkbenchProvider, useWorkbenchStore } from './workbenchStore';
export {
  ChatProvider,
  useChatStore,
  useChatStream,
  useChatApproval,
  useChatInterview,
  useChatNotice,
} from './chatStore';

export function FlintwayProvider({ children }: { children: React.ReactNode }) {
  return (
    <UIProvider>
      <WorkbenchProvider>
        <ChatProvider>{children}</ChatProvider>
      </WorkbenchProvider>
    </UIProvider>
  );
}

/**
 * 聚合兼容 Hook：为尚未迁移到细粒度 store 的组件提供统一入口。
 * 新组件与低频组件请优先按需使用 useUIStore / useWorkbenchStore，
 * chat 域再细分为 useChatStream / useChatApproval / useChatInterview / useChatNotice，
 * 避免高频流式对话更新触发整树重渲染。
 */
export function useFlintway() {
  const ui = useUIStore();
  const wb = useWorkbenchStore();
  const chat = useChatStore();
  return { ...ui, ...wb, ...chat };
}
