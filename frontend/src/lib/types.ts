export type ThemeMode = 'dark' | 'light';
export type PlatformMode = 'web' | 'desktop';
export type PermissionMode = 'readonly' | 'ask' | 'fast' | 'auto';
export type LeftView = 'sessions' | 'explorer' | 'changes';
/** 设置分类：不常用功能全部收进这里，一级界面只留今天/项目/对话/右栏/铃铛/设置 */
export type SettingsSection =
  | 'general'
  | 'model'
  | 'agent'
  | 'proactive'
  | 'perception'
  | 'automation'
  | 'extensions'
  | 'pet'
  | 'appearance'
  | 'shortcuts'
  | 'advanced';
export type ActiveView =
  | 'today'
  | 'chat'
  | 'personal'
  | 'perception'
  | 'clipboard'
  | 'schedules'
  | 'tasks'
  | 'knowledge'
  | 'extensions'
  | 'models'
  | 'security'
  | 'metrics'
  | 'settings';
export type WorkbenchTab =
  | 'preview'
  | 'files'
  | 'artifact'
  | 'timetravel'
  | 'replay'
  | 'tools'
  | 'models'
  | 'permissions'
  | 'metrics'
  | 'config'
  | 'extensions'
  | 'tasks'
  | 'schedules'
  | 'terminal'
  | 'settings';

export interface Attachment {
  url: string;
  name?: string;
  mime?: string;
  type?: string;
  text?: string;
}

export interface SessionItem {
  id: string;
  title: string;
  archived?: boolean;
  pinned?: boolean;
  project_id?: string;
  updated_at?: string;
  message_count?: number;
}

export interface ViewMessage {
  role: 'user' | 'assistant' | 'system' | 'tool';
  content: string;
  reasoning?: string;
  attachments?: Attachment[];
  tool_calls?: Array<{
    id?: string;
    function?: { name?: string; arguments?: string };
  }>;
}

export interface ToolCallItem {
  id: string;
  name: string;
  arguments: string;
  phase: 'start' | 'done' | 'error' | 'confirm' | 'denied';
  detail?: string;
  brief?: string;
  startLine?: number | null;
  endLine?: number | null;
  startedAt: number;
  durationMs?: number;
}

export interface ToolGroup {
  key: string;
  name: string;
  filePath?: string;
  startLine?: number | null;
  endLine?: number | null;
  calls: ToolCallItem[];
}

export interface RetryNotice {
  id: string;
  message: string;
}

/** 交错渲染段：思考/回复/工具按时间顺序，见 lib/segments。 */
export type TurnSegment =
  | { kind: 'reasoning'; text: string }
  | { kind: 'text'; text: string }
  | { kind: 'tool'; groupKey: string };

export interface AssistantTurnData {
  id: string;
  promptForRetry?: string;
  /** 对应用户轮次 0-based 索引，任意条重试/回退定位用。 */
  turnIndex?: number;
  reasoning: string;
  content: string;
  toolGroups: ToolGroup[];
  /** 交错段序（新回合有，历史回合无则走旧渲染）。 */
  segments?: TurnSegment[];
  retries: RetryNotice[];
  status: 'streaming' | 'done' | 'error' | 'aborted';
  interrupted?: boolean;
  error?: string;
  /** chat:error 结构化分类（core ModelError 同口径），错误卡分层展示。 */
  errorDetail?: {
    category?: string;
    title?: string;
    suggestion?: string;
    detail?: string;
    status_code?: number;
  };
  startedAt: number;
  finishedAt?: number;
}

export interface UserMessageData {
  id: string;
  content: string;
  attachments: Attachment[];
  turnIndex: number;
  /** 乐观气泡：已上屏、评估/后端尚未确认；确认后转正不重复建条。 */
  pending?: boolean;
  /** 本地乐观建条标记（历史条目无此标记），供事件对账去重。 */
  optimistic?: boolean;
  /** 已与后端事件/发送对账，injected/preempt 不再匹配它。 */
  reconciled?: boolean;
  /** pending 阶段：assessing 判断是否先确认 / queued 排队等当前回复 / sending 已发出等首字。 */
  phase?: 'assessing' | 'queued' | 'sending';
  /** 乐观气泡上屏时刻（ms），进度计时用。 */
  createdAt?: number;
}

/** 预演事务事件（来自 /api/native/events 的 `dryrun` SSE），与聊天轮次无关、独立成条。 */
export interface DryRunEventData {
  phase: 'staged' | 'committing' | 'verify' | 'rollback' | 'committed' | string;
  staged?: { id: string; tool: string; summary: string; tier?: string }[];
  commit_count?: number;
  verify?: VerifyResult;
  rolled_back?: boolean;
  rollback_details?: string[];
  rollback_errors?: string[];
}

export interface DryRunNoticeData {
  id: string;
  event: DryRunEventData;
  at: number;
}

/** 成本核算事件：每轮计费 / 软限 / 硬限 / 单次 Run 限（对应后端 EventCost） */
export interface CostEventData {
  phase: 'billed' | 'soft_limit' | 'hard_limit' | 'per_run' | string;
  model?: string;
  request_cost?: number;
  session_cost: number;
  run_cost: number;
  soft_limit?: number;
  hard_limit?: number;
  per_run_limit?: number;
  request_count?: number;
  unmapped?: boolean;
  timestamp?: string;
}

/** 审批处理完后留在对话流里的记录卡（停靠卡/内嵌卡/右栏三处处理都生成同一条）。 */
export interface ApprovalNoticeData {
  id: string;
  /** tool = 工具审批；plan = 计划确认 */
  source: 'tool' | 'plan';
  /** 人话摘要，如「删除文件 旧照片.zip」 */
  summary: string;
  approved: boolean;
  /** 本会话总是允许 / 放行全部非高危 */
  always?: boolean;
  reason?: string;
  at: number;
}

export type ChatEntry =
  | { kind: 'user'; data: UserMessageData }
  | { kind: 'assistant'; data: AssistantTurnData }
  | { kind: 'dryrun'; data: DryRunNoticeData }
  | { kind: 'proactive'; data: ProactiveMessageData }
  | { kind: 'approval'; data: ApprovalNoticeData };

export interface LiveStep {
  title?: string;
  text?: string;
  status?: 'pending' | 'in_progress' | 'done' | 'skipped' | 'failed';
}

export interface ConfirmPayload {
  confirm_id: string;
  tool_call_id?: string;
  name: string;
  arguments: string;
  tier?: string;
  tier_label?: string;
  reason?: string;
  permission_mode?: PermissionMode;
  fast_l1_granted?: boolean;
  /** 审批过期时刻（unix 毫秒）：卡片倒计时，超时后端广播 approval_expired 摘卡 */
  expires_at?: number;
  /** 后台运行（自动化/定时）触发，无活跃聊天流 */
  background?: boolean;
}

export interface AskQuestion {
  question: string;
  options?: string[];
  multi_select?: boolean;
}

export interface AskUserPayload {
  ask_id: string;
  questions: AskQuestion[];
  expires_at?: number;
  background?: boolean;
}

export interface PlanApprovalPayload {
  plan_id: string;
  phase: string;
  plan: string;
  expires_at?: number;
  background?: boolean;
}

/** chat:approval_expired 载荷：审批超时/运行中断，前端摘卡并提示已按拒绝。 */
export interface ApprovalExpiredPayload {
  kind: 'confirm' | 'plan' | 'ask_user' | string;
  id: string;
  confirm_id?: string;
  plan_id?: string;
  ask_id?: string;
  title?: string;
  reason?: 'timeout' | 'interrupted' | string;
  expires_at?: number;
}

/* ---------- 反问式需求摸底（interview，与 web 同契约） ---------- */

export type InterviewStage =
  | 'intake'
  | 'decompose'
  | 'questioning'
  | 'planning'
  | 'confirming'
  | 'ready'
  | 'aborted'
  | string;

export interface InterviewOption {
  id: string;
  label: string;
  /** 契约字段；core interview.Option 的同义字段为 explanation，两者都兼容。 */
  description?: string;
  explanation?: string;
}

export interface InterviewQuestion {
  decision_id: string;
  question: string;
  why?: string;
  options?: InterviewOption[];
  /** 术语 -> 通俗解释 */
  terms?: Record<string, string>;
  /** 含本题在内还剩的问题数（后端未给时不展示进度） */
  remaining?: number;
  default?: string;
}

export interface InterviewAnswer {
  decision_id: string;
  value: string;
  label?: string;
  source?: 'chosen' | 'free' | 'assumed' | 'skipped' | string;
}

export interface RequirementSheet {
  goal: string;
  decisions?: InterviewAnswer[];
  /** 默认值假设项，执行时需留意 */
  undecided?: string[];
  created_at?: string;
}

export interface InterviewPlanStep {
  title: string;
  detail?: string;
  depends_on?: string[];
  acceptance?: string;
}

/** 对应 core interview.Plan 的 JSON 字段。 */
export interface InterviewPlan {
  goal: string;
  in_scope?: string[];
  out_of_scope?: string[];
  steps: InterviewPlanStep[];
  tradeoffs?: string[];
  acceptance?: string[];
  risks?: string[];
}

export interface InterviewResponse {
  /** 仅 assess 响应：direct 直接发送 / interview 先反问（已建访谈） */
  decision?: 'direct' | 'interview';
  /** 为什么直接做 / 为什么要先问（一句话） */
  reason?: string;
  /** 评估降级（无模型/评估失败改 direct）时为 true，UI 须 toast 明示 */
  degraded?: boolean;
  degraded_reason?: string;
  interview_id: string;
  stage: InterviewStage;
  question?: InterviewQuestion | null;
  sheet?: RequirementSheet | null;
  plan?: InterviewPlan | null;
  execution_prompt?: string;
  message?: string;
}

/** 前端维护的一次访谈状态（对话流内嵌卡片的数据源）。 */
export interface InterviewState {
  interviewId: string;
  goal: string;
  stage: InterviewStage;
  question?: InterviewQuestion | null;
  sheet?: RequirementSheet | null;
  plan?: InterviewPlan | null;
  /** 评估判定需要先问的理由，卡片明示 */
  reason?: string;
  busy: boolean;
  error?: string;
  /** 目标消息的乐观气泡 id：确认执行/放弃时对账，不双气泡。 */
  optimisticId?: string;
}

/* ---------- 主动唤醒（proactive） ---------- */

/** Wails 事件 proactive:message 的载荷归一化结果。 */
export interface ProactiveMessageData {
  id: string;
  title: string;
  body: string;
  session_id?: string;
  source_conversation_id?: string;
  notice_id?: string;
  /** 毫秒时间戳（事件 created_at 归一化到毫秒） */
  at: number;
}

/* ---------- 铃铛（运行中任务 + 完成提醒） ---------- */

export interface BellRunningTask {
  id: string;
  title: string;
  kind?: string;
  status: string;
  /** ISO 字符串或 epoch（秒/毫秒），前端统一归一化 */
  started_at: string | number;
  session_id?: string;
  /** 简要审核内容 */
  summary?: string;
  needs_approval?: boolean;
  cancellable?: boolean;
}

export interface BellNotice {
  id: string;
  title: string;
  body?: string;
  kind?: string;
  created_at: string | number;
  session_id?: string;
  /** 有源对话 id；空 = 无源全局，只进铃铛，点击开新对话分析 */
  source_conversation_id?: string;
  project_id?: string;
  /** 无源点击新建对话时自动发送的分析指令 */
  prompt?: string;
  read: boolean;
}

export interface BellResponse {
  running: BellRunningTask[];
  notices: BellNotice[];
  unread: number;
  /** 待审批数（审批登记表）：全部已读后角标保留此数 */
  pending_approvals?: number;
}

export interface ModelEndpoint {
  model: string;
  base_url?: string;
  custom?: boolean;
  has_api_key?: boolean;
}

export interface RemoteModel {
  id: string;
  name?: string;
  owned_by?: string;
}

export interface ModelGroup {
  id: string;
  name: string;
  base_url: string;
  api_key?: string;
  has_api_key?: boolean;
  models: string[];
}

export interface ModelsResponse {
  current: string;
  models: string[];
  endpoints?: ModelEndpoint[];
  groups?: ModelGroup[];
  persistent?: boolean;
  added?: number;
  /** run 进行中切模型已排队，当前任务结束后自动应用 */
  pending?: boolean;
  pending_model?: string;
}

export interface ToolDef {
  name: string;
  description: string;
}

export interface MetricsData {
  total_requests: number;
  failed_requests: number;
  avg_latency_ms?: number;
  total_tokens: number;
  cached_prompt_tokens?: number;
  cache_creation_tokens?: number;
  cache_hit_rate?: number;
  cost_usd?: number;
  cost_by_model?: Record<string, number>;
  tools?: Record<
    string,
    {
      calls: number;
      success: number;
      avg_duration_ms: number;
    }
  >;
}

export interface RAGStatus {
  enable: boolean;
  dir: string;
  chunks: number;
}

export interface MetaResponse {
  mode: PlatformMode;
  workdir: string;
  /** 授权范围：default=Flintway 默认工作区 / folder=用户绑定的文件夹 / home=整个主目录（显式授权） */
  workspace_scope?: 'default' | 'folder' | 'home' | '';
  default_workspace?: string;
  model: string;
  models: string[];
  permission_mode: PermissionMode;
  fast_l1_granted: boolean;
  risky_tools: string[];
  session_allowed: string[];
  rag: RAGStatus;
  metrics: MetricsData;
  context_tokens: number;
  max_context_tokens: number;
}

export interface FSNode {
  name: string;
  path: string;
  is_dir: boolean;
  size?: number;
  children?: FSNode[];
}

export interface DiffFile {
  path: string;
  status: string;
  diff?: string;
}

export interface WorkspaceProject {
  name: string;
  path: string;
}

export interface ProjectItem {
  id: string;
  name: string;
  /** 可选绑定的本地文件夹；不绑时为空，项目只是把一件事的对话收拢在一起 */
  path?: string;
  icon?: string;
  instructions?: string;
  /** 绑定路径是用户显式选文件夹授权的 */
  path_authorized?: boolean;
  /** 旧默认把整个主目录当工作区，已收回，需用户重新选文件夹授权 */
  needs_reauth?: boolean;
  /** 来源：manual=用户新建/认领，auto=旧版本自动创建，空=未知存量 */
  source?: string;
  /** 疑似旧版本自动建的项目，可一键清理（对话保留） */
  auto_candidate?: boolean;
  created_at?: number;
  updated_at?: number;
}

export interface WorkspaceBrowseData {
  ok: boolean;
  path: string;
  parent?: string;
  roots?: Array<{ name: string; path: string }>;
  dirs?: Array<{ name: string; path: string }>;
  error?: string;
}

export interface PlatformCaps {
  hostFS: boolean;
  nativeWindow: boolean;
  desktopShell: boolean;
  nativeFiles: boolean;
  appExtra: boolean;
  allowShell: boolean;
  unrestrictedFS: boolean;
  hostBridge: boolean;
}

export interface UserSettings {
  scale?: number;
  reduceMotion?: boolean;
  defaultPerm?: PermissionMode;
  proMode?: boolean;
}

export interface ScheduleJob {
  id: string;
  name: string;
  schedule: string;
  prompt: string;
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  last_status?: string;
  last_error?: string;
}

/** 自动化任务（feat/automation）：定时/事件/配方统一模型，legacy 为旧 schedules。 */
export interface AutomationTask {
  id: string;
  name: string;
  source: 'nl' | 'recipe' | 'manual' | 'legacy';
  kind: 'schedule' | 'file' | 'clipboard' | 'app_start';
  prompt: string;
  schedule?: string;
  once_at?: string;
  watch_dir?: string;
  debounce_sec?: number;
  clipboard_kinds?: string[];
  cooldown_sec?: number;
  recipe_id?: string;
  direct_kind?: string;
  parse_note?: string;
  enabled: boolean;
  legacy?: boolean;
  human: string;
  next_run_at?: string;
  last_run_at?: string;
  created_at: string;
  updated_at: string;
}

export interface AutomationRun {
  id: string;
  task_id: string;
  task_name: string;
  trigger: string;
  status: 'ok' | 'error' | 'suppressed';
  summary: string;
  output?: string;
  session_id?: string;
  started_at: string;
  finished_at: string;
}

export interface AutomationRecipe {
  id: string;
  name: string;
  description: string;
  kind: string;
  human: string;
  needs_model: boolean;
  enabled_task_id?: string;
}

export interface NLParseResult {
  name: string;
  schedule?: string;
  once_at?: string;
  prompt: string;
  parse_source: 'model' | 'rule';
  parse_note?: string;
  human: string;
}

export interface TaskHistoryItem {
  name: string;
  at: string;
}

export interface ApprovalRecord {
  tool: string;
  approved: boolean;
  always: boolean;
  reason?: string;
  at: string;
}

export interface PreviewState {
  kind: 'empty' | 'file' | 'diff' | 'image';
  path: string;
  /** file/diff 为文本内容；image 为 data_url。 */
  content: string;
  startLine?: number | null;
  endLine?: number | null;
}

export interface CheckpointItem {
  id: string;
  label?: string;
  turn?: number;
  created_at?: string;
  message_count?: number;
  token_count?: number;
}

export interface StagedActionItem {
  id?: string;
  tool?: string;
  name?: string;
  arguments?: string;
  reason?: string;
  created_at?: string;
}

export interface DryRunState {
  enabled: boolean;
  staged: StagedActionItem[];
}

export interface VerifyResult {
  configured: boolean;
  command?: string;
  ok: boolean;
  exit_code?: number;
  duration_ms: number;
  output?: string;
  timed_out?: boolean;
  err?: string;
}

export interface CommitResultItem {
  id: string;
  tool: string;
  summary: string;
  output?: string;
  error?: string;
  rolled_back?: boolean;
}

export interface CommitOutcome {
  results: CommitResultItem[];
  verify?: VerifyResult | null;
  rolled_back: boolean;
  rollback_details?: string[];
  rollback_errors?: string[];
}

export interface VerifyConfig {
  command: string;
  args?: string;
  cwd?: string;
  timeout?: string;
  on_fail?: 'rollback' | 'keep';
}

export interface VerifyState {
  configured: boolean;
  verifier: string;
  config?: VerifyConfig;
}

export interface ReplayOptions {
  model?: string;
  system_prompt?: string;
  tools?: string[];
  max_steps?: number;
  worktree?: boolean;
  keep_worktree?: boolean;
}

export interface ReplayResult {
  replay_id: string;
  origin_run: string;
  task?: string;
  model: string;
  system_prompt?: string;
  tool_set?: string[];
  steps: number;
  tool_seq?: string[];
  files_touched?: string[];
  tokens: number;
  cost_usd: number;
  duration_ms: number;
  stop_reason: string;
  answer?: string;
  worktree_path?: string;
  worktree_branch?: string;
  worktree_diff?: string;
  created_at?: string;
  error?: string;
}

export interface ReplayDiff {
  a: string;
  b: string;
  tool_seq_only_a?: string[];
  tool_seq_only_b?: string[];
  diverge_step: number;
  same_files: boolean;
  files_only_a?: string[];
  files_only_b?: string[];
  cost_delta: number;
  tokens_delta: number;
  steps_delta: number;
  same_stop_reason: boolean;
  answer_similarity: number;
}

export interface ReplaySummary {
  replay_id: string;
  origin_run: string;
  model: string;
  steps: number;
  tokens: number;
  cost_usd: number;
  stop_reason: string;
  created_at?: string;
}

export interface ExperienceItem {
  id: string;
  scope?: string;
  title?: string;
  content?: string;
  lesson?: string;
  tags?: string[];
  created_at?: string;
}

export interface BackgroundTask {
  id: string;
  command?: string;
  status?: string;
  pid?: number;
  exit_code?: number;
  started_at?: string;
}

export interface CacheStats {
  entries?: number;
  size?: number;
  hits?: number;
  misses?: number;
  hit_rate?: number;
  [key: string]: unknown;
}

export interface ModelHealthItem {
  model: string;
  healthy?: boolean;
  status?: string;
  cooldown_until?: string;
  failures?: number;
  last_error?: string;
  [key: string]: unknown;
}

export interface AppStateResponse {
  theme: ThemeMode;
  scale: number;
  reduce_motion: boolean;
  pro_mode: boolean;
  default_perm: PermissionMode;
  hidden_extensions: string[];
  enabled_presets: string[];
  session_tabs: string[];
  approval_history: ApprovalRecord[];
  task_history: TaskHistoryItem[];
  quiet_hours_enabled?: boolean;
  quiet_start?: string;
  quiet_end?: string;
  focus_dnd?: boolean;
  start_on_briefing?: boolean;
}

export interface SystemHealthSnapshot {
  mem_used_pct: number;
  disk_free_pct: number;
  disk_free_gb: number;
  status: 'ok' | 'warn';
  summary: string;
  checked_at: number;
}

export interface MemoryCandidateItem {
  id: string;
  category: string;
  content: string;
  session_id: string;
  status: string;
  created_at: number;
}

export interface MorningBriefingData {
  date: string;
  nickname: string;
  pending_todos: number;
  done_todos: number;
  memories_count: number;
  pending_candidates: number;
  schedules: number;
  top_todos?: PersonalTodo[];
  recent_archive?: string;
  mail_mcp_connected: boolean;
  health: SystemHealthSnapshot;
}

export interface SceneStepItem {
  type: string;
  target: string;
  layout?: string;
  timeout_sec?: number;
}

export interface SceneSpecItem {
  id: string;
  name: string;
  desc: string;
  steps: SceneStepItem[];
}

export interface BatchOpItem {
  action: string;
  src: string;
  dst?: string;
  backup_path?: string;
  size_bytes?: number;
  reason?: string;
}

export interface BatchOpRecord {
  op_id: string;
  title: string;
  items: BatchOpItem[];
  status: 'pending' | 'applied' | 'undone';
  created_at: number;
}

export interface ExtensionPreset {
  id: string;
  name: string;
  desc: string;
  icon: string;
  guide: string;
  enabled: boolean;
}

export interface ExtensionToolItem {
  name: string;
  description: string;
  source: string;
  label: string;
  category: string;
  hidden: boolean;
}

export interface ExtensionsResponse {
  presets: ExtensionPreset[];
  tools: ExtensionToolItem[];
  hidden: string[];
  enabled_presets: string[];
}

export interface RuntimeInfo {
  name: string;
  available: boolean;
  path?: string;
}

export interface RuntimeCheckResult {
  node: RuntimeInfo;
  npx: RuntimeInfo;
  python: RuntimeInfo;
  uvx: RuntimeInfo;
}

export interface MCPPresetSpec {
  id: string;
  name: string;
  desc: string;
  icon: string;
  transport: string;
  command: string;
  args: string[];
  env_keys?: string[];
  guide: string;
  installed: boolean;
  running: boolean;
  server_id?: string;
}

export interface MCPServerStatus {
  id: string;
  name: string;
  preset_id?: string;
  transport: 'stdio' | 'http' | string;
  command?: string;
  args?: string[];
  url?: string;
  // 凭据已脱敏：后端只回传是否已配置令牌与 env 键名，绝不回明文。
  has_token: boolean;
  env_keys?: string[];
  auto_start: boolean;
  enabled: boolean;
  status: 'stopped' | 'starting' | 'running' | 'error' | string;
  error?: string; // 人话原因 + 修复建议
  error_code?: string;
  error_hint?: string;
  error_detail?: string; // 子进程 stderr 摘要
  tools_count: number;
  tools?: string[];
  server_name?: string;
}

export interface MCPSelfCheck {
  checked: boolean;
  ok: boolean;
  tools_count?: number;
  error_code?: string;
  error?: string;
  error_hint?: string;
}

export interface MCPServersResponse {
  runtimes: RuntimeCheckResult;
  servers: MCPServerStatus[];
  presets: MCPPresetSpec[];
}

// --- E2 MCP 安全四防线（GET /api/mcp/security） ---

export interface MCPSecurityDecision {
  allowed: boolean;
  code?: string;
  message?: string;
  hint?: string;
  requires?: string; // enable_developer_mode|authorize_connector|confirm_first_launch|authorize_write_scope|fix_url
  warnings?: string[];
}

export interface MCPSecurityGrant {
  connector_id: string;
  authorized: boolean;
  first_launch_confirmed: boolean;
  launched_once: boolean;
  write_scope_authorized: boolean;
}

export interface MCPSecurityConnector {
  id: string;
  name: string;
  transport: string; // http | stdio
  origin: string; // builtin_preset | market | custom | remote_vendor
  decision: MCPSecurityDecision;
  grant?: MCPSecurityGrant;
  pending_write_scopes?: string[];
}

export interface MCPSecurityResponse {
  developer_mode: boolean;
  developer_mode_warning: string;
  banner: { visible: boolean; level?: string; text?: string; stdio_connectors?: string[] };
  secret_backend: string;
  secret_degraded: boolean;
  storage_note: string;
  connectors: MCPSecurityConnector[];
}

// --- MCP 生态：市场 / OAuth / 工具权限 / 健康（feat/mcp-ecosystem） ---

export type MCPToolPerm = 'enabled' | 'approval' | 'disabled';

export interface MCPMarketEntry {
  id: string;
  name: string;
  desc: string;
  category: string;
  tags?: string[];
  transport: 'stdio' | 'http' | string;
  command?: string;
  args?: string[];
  env_keys?: string[];
  url?: string;
  homepage?: string;
  source?: string;
  risk?: 'low' | 'medium' | 'high' | string;
  guide?: string;
  oauth?: { client_id?: string; auth_url?: string; token_url?: string; scopes?: string[] };
  installed: boolean;
  running: boolean;
  server_id?: string;
}

export interface MCPMarketResponse {
  entries: MCPMarketEntry[];
  categories: string[];
  source: 'registry' | 'cache' | 'builtin' | string;
  source_note: string;
  catalog_name?: string;
  registry_url: string;
  warning?: string;
  total: number;
}

export interface MCPToolPermView {
  name: string;
  perm: MCPToolPerm;
  exposed_to_model: boolean;
}

export interface MCPHealthView {
  id: string;
  name: string;
  transport: string;
  url?: string;
  status: 'connected' | 'connecting' | 'disconnected' | 'error' | string;
  error?: string;
  error_code?: string;
  error_hint?: string;
  error_detail?: string;
  health: {
    desired: boolean;
    ever_connected: boolean;
    reconnect_attempts: number;
    next_retry_at?: string;
    connected_at?: string;
    last_error?: string;
    last_error_code?: string;
    last_error_hint?: string;
    last_error_detail?: string;
    note?: string;
  };
  oauth: {
    configured: boolean;
    connected: boolean;
    expires_at?: string;
    scope?: string;
    client_id?: string;
    has_static_token: boolean;
    storage_note: string;
  };
  tools: MCPToolPermView[];
  tools_count: number;
  exposed_count: number;
}

export interface MCPHealthResponse {
  servers: MCPHealthView[];
  storage_note: string;
  max_reconnect: number;
}

export interface PersonalProfile {
  nickname: string;
  language: string;
  reply_style: string;
  work_hours: string;
  notes_dir: string;
  downloads_dir: string;
  bio: string;
  morning_brief_at: string;
}

export interface PersonalMemory {
  id: string;
  category: string;
  content: string;
  tags?: string[];
  weight: number;
  source: string;
  source_detail?: string;
  created_at?: string;
  updated_at: string;
}

export interface PersonalTodo {
  id: string;
  title: string;
  notes?: string;
  due_at?: string;
  remind_at?: string;
  priority: 'low' | 'normal' | 'high' | string;
  status: 'pending' | 'done' | string;
  tags?: string[];
  recurrence?: string;
  cron_job_id?: string;
  created_at: string;
  updated_at: string;
}

/** 本地日历事件（/api/calendar/events；与待办边界：发生的事 vs 要做完的事）。 */
export interface CalendarEvent {
  id: string;
  title: string;
  notes?: string;
  location?: string;
  start_at: string;
  end_at: string;
  all_day?: boolean;
  remind_before_minutes: number;
  recurrence?: string;
  created_at: string;
  updated_at: string;
}

export interface PersonalBriefing {
  nickname: string;
  pending_todos: number;
  done_todos: number;
  memories_count: number;
  schedules: number;
  top_todos: PersonalTodo[];
  date: string;
}

export interface SuggestAction {
  id: string;
  label: string;
  prompt: string;
}

export interface ClipboardEntry {
  id: string;
  kind: string;
  preview: string;
  text: string;
  actions?: SuggestAction[];
  created_at: string;
}

export interface ClipboardDBItem {
  id: string;
  hash: string;
  kind: string;
  content: string;
  preview: string;
  source_app?: string;
  pinned: boolean;
  created_at: number;
  used_at: number;
}

export interface DocSourceItem {
  id: string;
  name: string;
  root_path: string;
  source_type: 'notes' | 'personal_dir';
  enabled: boolean;
  last_scan: number;
}

export interface DocSearchHitItem {
  path: string;
  file_name: string;
  ext: string;
  source_id: string;
  source_type: string;
  snippet: string;
  mtime: number;
}

export interface IndexStatsItem {
  source_id: string;
  scanned: number;
  indexed: number;
  skipped: number;
  removed: number;
}

export interface ArchiveRule {
  id: string;
  name: string;
  source_dir: string;
  auto_watch: boolean;
  enabled: boolean;
  categories?: Record<string, string>;
  last_run_at?: string;
}

export interface ArchiveMove {
  from: string;
  to: string;
}

export interface ArchiveOperation {
  id: string;
  rule_id: string;
  rule_name: string;
  dry_run: boolean;
  moves: ArchiveMove[];
  undone: boolean;
  at: string;
}

export type PetActionState =
  | 'idle'
  | 'sleeping'
  | 'listening'
  | 'thinking'
  | 'reading'
  | 'working'
  | 'talking'
  | 'waiting_approval'
  | 'celebrating'
  | 'confused';

export interface PetState {
  state: PetActionState;
  bubble?: string;
  tool_name?: string;
  detail?: string;
  skin_id: string;
  bubble_enabled: boolean;
  visible: boolean;
  x?: number;
  y?: number;
  updated_at: number;
}

export interface PetSkin {
  id: string;
  name: string;
  renderer: string;
  author?: string;
}

/* ---------- 感知 + 记忆人格（feat/perception-memory） ---------- */

export interface PerceptionSettings {
  foreground_enabled: boolean;
  clipboard_enabled: boolean;
  screen_enabled: boolean;
  memory_extract_enabled: boolean;
  proactive_enabled: boolean;
  paused: boolean;
  blacklist_extra?: string[];
  dwell_minutes?: number;
}

export interface PerceptionStatus {
  settings: PerceptionSettings;
  collecting: string[];
  blocked: boolean;
  capabilities: {
    platform: string;
    host: boolean;
    foreground: string;
    screen: string;
    clipboard: string;
  };
  blacklist: string[];
  foreground?: { app: string; title: string; since: string; dwell_minutes: number };
  clipboard?: { kind: string; preview: string; at: string };
  last_screen_look_at?: string;
}

/** 完整本地设置（settings.json），与后端 server.Settings 对应。敏感项不在此结构内。 */
export interface AppSettings {
  version: number;
  general: {
    default_view: 'today' | 'chat';
    language: string;
    launch_at_login: boolean;
    onboarded: boolean;
    onboarding_purposes?: string[];
  };
  model: { default_model?: string };
  agent: {
    default_perm: PermissionMode;
    master_mode_default: boolean;
    /** 自动反问：发送前判断模糊/高风险才先问，默认开，可关 */
    auto_interview: boolean;
    /** 审批提醒（输入框上方停靠卡），默认开；关掉只留对话流内嵌卡 + 右栏步骤树 */
    approval_reminder: boolean;
  };
  proactive: {
    enabled: boolean;
    quiet_hours_enabled: boolean;
    quiet_start: string;
    quiet_end: string;
    focus_dnd: boolean;
    start_on_briefing: boolean;
  };
  perception: PerceptionSettings;
  automation: { enabled: boolean; clipboard_suggest: boolean };
  extensions: { hidden_extensions: string[]; enabled_presets: string[] };
  pet: { visible: boolean; bubble_enabled: boolean; skin_id: string };
  appearance: { theme: ThemeMode; scale: number; reduce_motion: boolean; pro_mode: boolean };
  shortcuts: {
    toggle_sidebar: string;
    new_chat: string;
    open_settings: string;
    command_palette: string;
    quick_ask: string;
  };
  layout: {
    left_collapsed: boolean;
    right_open: boolean;
    right_width: number;
    right_tab: string;
    projects_open: boolean;
    chats_open: boolean;
  };
  advanced: { log_level: string };
}

export interface SettingsResponse {
  settings: AppSettings;
  path: string;
  restart_required_fields: string[];
  ignored_sensitive_keys?: string[];
  error?: string;
}
