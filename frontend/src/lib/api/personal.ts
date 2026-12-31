// 个人资料/记忆/待办/简报/经验。统一经 request(method, path, body) 收口，见 ./request。
import { request } from './request';
import type {
  ExperienceItem,
  MemoryCandidateItem,
  MorningBriefingData,
  PersonalBriefing,
  PersonalMemory,
  PersonalProfile,
  PersonalTodo,
  CalendarEvent,
} from '../types';

export const personalApi = {
  // Personal Profile, Memories & Todos
  getPersonalProfile: () => request<PersonalProfile>('GET', '/api/personal/profile'),
  updatePersonalProfile: (patch: PersonalProfile) =>
    request<PersonalProfile>('PUT', '/api/personal/profile', patch),
  listPersonalMemories: (q = '') =>
    request<{ memories: PersonalMemory[] }>('GET', '/api/personal/memories' + (q ? `?q=${encodeURIComponent(q)}` : '')),
  addPersonalMemory: (payload: { category: string; content: string; tags?: string[] }) =>
    request<{ ok: boolean; memory: PersonalMemory }>('POST', '/api/personal/memories', payload),
  deletePersonalMemory: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/personal/memories/${encodeURIComponent(id)}`),
  listPersonalTodos: () => request<{ todos: PersonalTodo[] }>('GET', '/api/personal/todos'),
  createPersonalTodo: (payload: {
    title: string;
    notes?: string;
    due_at?: string;
    priority?: string;
    recurrence?: string;
  }) =>
    request<{ ok: boolean; todo: PersonalTodo }>('POST', '/api/personal/todos', payload),
  togglePersonalTodo: (id: string) =>
    request<{ ok: boolean; todo: PersonalTodo }>('POST', `/api/personal/todos/${encodeURIComponent(id)}/toggle`),
  deletePersonalTodo: (id: string) =>
    request<{ ok: boolean; id: string }>('DELETE', `/api/personal/todos/${encodeURIComponent(id)}`),
  snoozePersonalTodo: (id: string, minutes = 30) =>
    request<{ ok: boolean; todo: PersonalTodo }>(
      'POST',
      `/api/personal/todos/${encodeURIComponent(id)}/snooze`,
      { minutes },
    ),
  listCalendarEvents: (from?: string, to?: string) => {
    const q = new URLSearchParams();
    if (from) q.set('from', from);
    if (to) q.set('to', to);
    const qs = q.toString();
    return request<{ events: CalendarEvent[]; from: string; to: string }>(
      'GET',
      '/api/calendar/events' + (qs ? `?${qs}` : ''),
    );
  },
  getPersonalBriefing: () => request<PersonalBriefing>('GET', '/api/personal/briefing'),
  // Proactive Butler, Morning Briefing & Memory Candidates
  getProactiveBriefing: () => request<MorningBriefingData>('GET', '/api/proactive/briefing'),
  listMemoryCandidates: () =>
    request<{ candidates: MemoryCandidateItem[] }>('GET', '/api/proactive/memory-candidates'),
  resolveMemoryCandidate: (id: string, action: 'accept' | 'dismiss') =>
    request<{ ok: boolean }>('POST', '/api/proactive/memory-candidates/resolve', { id, action }),
  // Experiences
  listExperiences: (q = '') =>
    request<{ experiences: ExperienceItem[] }>('GET', '/api/experiences' + (q ? `?q=${encodeURIComponent(q)}` : '')),
  addExperience: (payload: { title: string; content: string; scope?: string; tags?: string[] }) =>
    request<ExperienceItem>('POST', '/api/experiences', payload),
  deleteExperience: (id: string) =>
    request<{ deleted: boolean }>('DELETE', `/api/experiences/${encodeURIComponent(id)}`),
  updatePersonalMemory: (id: string, payload: { category: string; content: string }) =>
    request<{ ok: boolean; memory: PersonalMemory }>('PUT', `/api/personal/memories/${encodeURIComponent(id)}`, payload),
};
