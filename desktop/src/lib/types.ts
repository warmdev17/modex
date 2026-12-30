export type DetailLevel = 'vibe' | 'tech';
export type InspectorTab = 'session' | 'files' | 'git' | 'checkpoints' | 'orch';
export type EditorChoice = 'auto' | 'code' | 'cursor' | 'zed' | 'windsurf' | 'antigravity' | 'subl' | 'terminal' | 'system';

export interface FilePreviewMeta {
  source: 'workspace' | 'attachment';
  kind: 'code' | 'image' | 'video' | 'binary';
  name: string;
  path: string;
  relative_path?: string;
  size: number;
  mime: string;
  language?: string;
  content?: string;
  truncated?: boolean;
  max_bytes?: number;
  svg_previewable?: boolean;
}

export type FileViewerTarget =
  | { source: 'workspace'; workspace: string; path: string; name?: string; lineStart?: number; lineEnd?: number }
  | { source: 'attachment'; path: string; name?: string; lineStart?: number; lineEnd?: number }
  | { source: 'image-url'; src: string; name: string };

export interface BridgeConfig {
  url: string;
  ws_url: string;
  token: string;
  version?: string;
}

export interface AgentInfo {
  id: string;
  label: string;
  ready: boolean;
  reason?: string;
  authSummary?: string;
  capabilities: string[];
}

export interface ProjectItem {
  id: string;
  name: string;
  root: string;
  roots: string[];
  source?: string;
}

export interface SessionItem {
  id: string;
  agent: string;
  title: string;
  workspace: string;
  projectId: string;
  updatedAt: number;
  archived?: boolean;
  active?: boolean;
}

export interface EffortOption {
  value: string;
  label: string;
  description?: string;
}

export interface ModelInfo {
  id: string;
  displayName: string;
  isDefault?: boolean;
  defaultEffort?: string;
  supportedEfforts?: EffortOption[];
}

export interface ModeOption {
  id: string;
  label: string;
  description?: string;
}

export interface SessionOptionChoice {
  value: string;
  label: string;
  description?: string;
  group?: string;
}

export interface SessionOption {
  id: string;
  name: string;
  category?: string;
  currentValue: string;
  options: SessionOptionChoice[];
}

export interface OrchestratorRoleChoice {
  value: string;
  label: string;
  effort?: string;
  effortLabel?: string;
}

export interface OrchestratorRoleGroup {
  family: string;
  choices: OrchestratorRoleChoice[];
}

export interface PermissionProfile {
  id: string;
  label: string;
  description?: string;
  allowed: boolean;
}

export interface SessionPermissionState {
  profile?: string;
  sandbox?: string;
  approvalPolicy?: string;
  approvalsReviewer?: string;
  profiles: PermissionProfile[];
}

export interface AttachmentItem {
  path: string;
  name: string;
  kind: 'image' | 'file';
  size?: number;
}

export type SubagentFilter = 'all' | 'running' | 'done';

export interface SubagentItem {
  id: string;
  label: string;
  hasLabel?: boolean;
  status: string;
  action?: string;
  openable?: boolean;
  live?: boolean;
}

export interface ToolEvent {
  id: string;
  kind: 'thought' | 'read' | 'search' | 'command' | 'file' | 'agent' | 'tool';
  title: string;
  detail?: string;
  status: 'running' | 'completed' | 'failed';
  exitCode?: number | null;
  startedAt?: number;
  durationMs?: number;
}

export interface TurnSummaryMeta {
  turnId: string;
  headline: string;
  leadKind: ToolEvent['kind'];
  totalSteps: number;
  thoughtCount: number;
  commandCount: number;
  webCount: number;
  fileCount: number;
  failedCount: number;
  diffAdded: number;
  diffRemoved: number;
  durationMs?: number;
  hasComputerUse?: boolean;
  loaded?: boolean;
  loading?: boolean;
  loadError?: string;
}

export interface PromptIndexEntry {
  id: string;
  turnId: string;
  preview: string;
  cursor: string;
}

export interface ChatMessage {
  id: string;
  role: 'user' | 'assistant' | 'system' | 'error';
  text: string;
  attachments: AttachmentItem[];
  browserTabs?: Array<{
    tabId: string;
    source: string;
    brand: string;
    title: string;
    url: string;
    marker: string;
  }>;
  tools: ToolEvent[];
  turnId?: string;
  turnSummary?: TurnSummaryMeta;
  streaming?: boolean;
  durationMs?: number;
  nativeMessageId?: string;
  createdAt: number;
}

export interface QuestionOption {
  label: string;
  value?: string;
  description?: string;
}

export interface QuestionItem {
  id: string;
  header?: string;
  question: string;
  multiSelect?: boolean;
  isOther?: boolean;
  otherId?: string;
  allowOther?: boolean;
  options: QuestionOption[];
}

export interface DecisionItem {
  id: string;
  method: string;
  threadId: string;
  reason: string;
  command: string;
  path?: string;
  choices: string[];
  questions: QuestionItem[];
}

export interface PendingPlanItem {
  threadId: string;
  turnId?: string;
  itemId?: string;
  planKey: string;
  text: string;
}

export interface RateLimitWindow {
  usedPercent: number;
  windowDurationMins?: number;
  resetsAt?: number;
}

export interface QuotaGroup {
  name: string;
  primary?: RateLimitWindow;
  secondary?: RateLimitWindow;
}

export interface SessionUsage {
  limitId?: string;
  limitName?: string;
  planType?: string;
  contextTokens?: number;
  totalTokens?: number;
  contextWindow?: number;
  primary?: RateLimitWindow;
  secondary?: RateLimitWindow;
  groups: QuotaGroup[];
  creditsRemaining?: number;
}

export interface SessionGoal {
  objective: string;
  status: string;
  tokenBudget?: number | null;
  tokensUsed?: number;
}

export interface SlashCommand {
  name: string;
  description: string;
  kind?: string;
}

export interface WorkspaceFile {
  name: string;
  relativePath: string;
  path?: string;
  size?: number;
}

export interface GitFileEntry {
  path: string;
  oldPath?: string;
  status: string;
  staged: boolean;
  untracked?: boolean;
  added: number;
  removed: number;
  binary?: boolean;
}

export interface GitStatus {
  isRepo: boolean;
  unsupportedReason?: string;
  repoRoot?: string;
  branch?: string;
  headOid?: string;
  upstream?: string;
  ahead: number;
  behind: number;
  detached?: boolean;
  unborn?: boolean;
  operationState?: string;
  stagedFiles: GitFileEntry[];
  unstagedFiles: GitFileEntry[];
  totalFiles: number;
  stashCount: number;
  busyReason?: string;
}

export interface GitBranch {
  name: string;
  current: boolean;
  upstream?: string;
  ahead: number;
  behind: number;
}

export interface CheckpointItem {
  id: string;
  threadId?: string;
  turnId?: string;
  kind?: string;
  summary?: string;
  createdAt: string;
  skippedLargeFiles?: number;
}

export interface CheckpointPreview {
  checkpointId: string;
  filesAdded: number;
  filesModified: number;
  filesDeleted: number;
  paths: Array<{ path: string; status: string }>;
  busy?: boolean;
  busyReason?: string;
  conflictPath?: string;
}

export interface OrchestratorStepAttachment {
  path: string;
  kind: 'image' | 'file' | string;
}

export interface OrchestratorTokenUsage {
  inputTokens?: number;
  cachedInputTokens?: number;
  outputTokens?: number;
  reasoningTokens?: number;
  totalTokens?: number;
  estimated?: boolean;
}

export interface OrchestratorStep {
  id: string;
  role: string;
  round?: number;
  agent: string;
  agentLabel?: string;
  accountId?: string;
  accountLabel?: string;
  model?: string;
  effort?: string;
  threadId?: string;
  turnId?: string;
  worktreePath?: string;
  reusedThread?: boolean;
  status: string;
  verdict?: string;
  summary?: string;
  output?: string;
  error?: string;
  attachments?: OrchestratorStepAttachment[];
  usage?: OrchestratorTokenUsage;
  startedAt?: number;
  finishedAt?: number;
}

export interface OrchestratorHandoffBrief {
  sourceThreadId?: string;
  sourceAgent?: string;
  sourceTitle?: string;
  goal?: string;
  planSummary?: string;
  skipPlanner?: boolean;
}

export interface OrchestratorPendingGate {
  gate: string;
  stepId?: string;
  title: string;
  summary?: string;
  resumeStage?: string;
  resumeRound?: number;
  resumeFeedback?: string;
  promptedAt?: number;
}

export interface OrchestratorRun {
  id: string;
  conversationId?: string;
  sourceThreadId?: string;
  sourceAgent?: string;
  entryMode?: string;
  projectId?: string;
  title?: string;
  goal: string;
  status: string;
  currentStepId?: string;
  maxReviewRounds?: number;
  reviewRound?: number;
  workspace: string;
  worktreeIsolation?: boolean;
  worktreePath?: string;
  worktreeBranch?: string;
  worktreeFallbackNote?: string;
  requirePlanApproval?: boolean;
  requireDeployApproval?: boolean;
  skipDeployer?: boolean;
  reuseRoleThreads?: boolean;
  softTokenBudget?: number;
  budgetAlertCount?: number;
  brief?: OrchestratorHandoffBrief;
  roleThreads?: Record<string, { threadId: string; agent: string }>;
  error?: string;
  finalSummary?: string;
  planText?: string;
  pendingGate?: OrchestratorPendingGate;
  tokenUsage?: OrchestratorTokenUsage;
  createdAt?: number;
  updatedAt?: number;
  finishedAt?: number;
  steps: OrchestratorStep[];
}

export type OrchestratorRoleKey = 'planner' | 'implementer' | 'reviewer' | 'deployer';

export interface OrchestratorResolvedRole {
  role: OrchestratorRoleKey | string;
  agent: string;
  agentLabel?: string;
  accountId: string;
  accountLabel?: string;
  model?: string;
  effort?: string;
  ready: boolean;
  reason?: string;
  isDefault: boolean;
}

export interface OrchestratorConfig {
  version: number;
  roles: OrchestratorResolvedRole[];
  worktreeIsolation: boolean;
  requirePlanApproval: boolean;
  requireDeployApproval: boolean;
  reuseRoleThreads: boolean;
  softTokenBudget: number;
}

export interface AccountOption {
  id: string;
  label: string;
  active: boolean;
  ready: boolean;
  authStatus?: string;
  authSummary?: string;
  integration?: string;
  removable: boolean;
  createdAt?: number;
}

export interface AgentAccountSummary {
  agent: string;
  label: string;
  multiAccount: boolean;
  installed: boolean;
  ready: boolean;
  authStatus: string;
  authSummary?: string;
  reason?: string;
  activeAccountId?: string;
  activeAccountLabel?: string;
  note?: string;
  accounts: AccountOption[];
}

export interface AccountLoginSession {
  loginId?: string;
  mode: 'device_code' | 'host_cli' | 'completed' | 'unsupported' | string;
  agent: string;
  accountId: string;
  verificationUrl?: string;
  userCode?: string;
  expiresInSec?: number;
  command?: string;
  note?: string;
}

export interface AccountLoginUpdateEvent {
  loginId: string;
  agent: string;
  accountId: string;
  status: 'completed' | 'cancelled' | 'failed' | string;
  error?: string;
}

export interface GitStashEntry {
  ref: string;
  message: string;
  createdAt?: string;
}

export interface HostUpdateCheck {
  currentVersion: string;
  latestVersion: string;
  updateAvailable: boolean;
  isDevBuild: boolean;
  prerelease: boolean;
  releaseUrl: string;
  publishedAt?: string;
  releaseNotes?: string;
  assetName?: string;
  assetSize?: number;
  reloadSupported: boolean;
}

export interface HostUpdateApplyResult {
  updated: boolean;
  currentVersion: string;
  targetVersion: string;
  installDir: string;
  assetName: string;
  sha256: string;
  prerelease: boolean;
  releaseUrl?: string;
  reloadSupported: boolean;
  reloadArmed: boolean;
  reloadNote?: string;
}

export interface TakeoverPrompt {
  threadId: string;
  agent: string;
  workspace: string;
  reason: string;
}

export interface TermSession {
  term_id: string;
  title?: string;
  cwd: string;
  shell: string;
  cols: number;
  rows: number;
  status: 'running' | 'exited' | string;
  exit_code?: number | null;
  offset: number;
}

export interface ThreadsUpdatedEvent {
  action: string;
  agent: string;
  threadId: string;
  title: string;
  workspace: string;
  projectId: string;
  deletedThreads: string[];
}

export interface ToastItem {
  id: number;
  text: string;
  isError?: boolean;
}

export type HostMode = 'local' | 'direct' | 'relay' | 'auto';
export type HostPlatform = 'posix' | 'windows';

export interface HostProfile {
  id: string;
  name: string;
  local?: boolean;
  mode: HostMode;
  platform: string;
  host?: string;
  port?: number;
  user?: string;
  host_fingerprint?: string;
  host_binary?: string;
  state_dir?: string;
  identity_path?: string;
  key_source: 'managed' | 'file' | 'none' | string;
  has_key: boolean;
  relay_url?: string;
  relay_tls_pin?: string;
  relay_host_id?: string;
  has_relay_token: boolean;
  cloud_managed?: boolean;
  updated_at?: number;
}

export interface HostSaveInput {
  id?: string;
  name: string;
  mode: 'direct' | 'relay' | 'auto';
  platform: HostPlatform;
  host?: string;
  port?: number;
  user: string;
  host_fingerprint: string;
  host_binary?: string;
  state_dir?: string;
  identity_path?: string;
  private_key_pem?: string;
  clear_managed_key?: boolean;
  relay_url?: string;
  relay_tls_pin?: string;
  relay_host_id?: string;
  relay_token?: string;
}

export interface HostListResponse {
  active_host_id: string;
  active_host_name: string;
  active_host_transport: string;
  hosts: HostProfile[];
}

export interface HostTestResult {
  ok: boolean;
  transport?: string;
  latency_ms: number;
  remote_version?: string;
  error?: string;
}

export interface ParsedPairURI {
  name?: string;
  host: string;
  alternates?: string[];
  port: number;
  user: string;
  host_fingerprint: string;
  platform: HostPlatform;
  host_binary?: string;
  state_dir?: string;
  pair_port?: number;
  tls_pin?: string;
  token?: string;
}

export interface LocalHostLogsResponse {
  lines: string[];
  source: string;
  state_dir?: string;
  error?: string;
}

export interface PairSessionResult {
  authorized_keys_path?: string;
  key_fingerprint?: string;
  device_name?: string;
  remote_addr?: string;
  warnings?: string[];
}

export interface PairSessionStatus {
  status: 'idle' | 'waiting' | 'prefill' | 'paired' | 'expired' | 'aborted' | 'cancelled' | 'error';
  mode?: string;
  uri?: string;
  qr_svg?: string;
  listen_addr?: string;
  expires_at?: string;
  payload?: {
    host?: string;
    ssh_port?: number;
    ssh_user?: string;
    ssh_pin?: string;
    platform?: HostPlatform;
    display_name?: string;
  };
  result?: PairSessionResult;
  error?: string;
}

export interface RelayDiscoveredHost {
  host_id: string;
  name: string;
  kind?: HostPlatform | string;
  online: boolean;
  ssh_user?: string;
  ssh_host_pin?: string;
  state_dir?: string;
  home_pop?: string;
  last_seen?: string;
}

export type PreviewViewportPreset = 'mobile' | 'tablet' | 'desktop';

export interface PreviewTarget {
  id: string;
  url: string;
  host: string;
  port: number;
  label: string;
  source: 'registered' | 'detected' | string;
  listening: boolean;
  workspaceMatch: boolean;
  process: string;
  workspace: string;
}

export interface PreviewTunnelSession {
  active?: boolean;
  tunnel_id: string;
  host_id: string;
  target_host: string;
  target_port: number;
  local_port: number;
  origin: string;
  url: string;
  bridge_token: string;
}

export interface PreviewConsoleError {
  message: string;
  source: string;
  line: number;
  timestampMs: number;
}

export interface PreviewNetworkError {
  method: string;
  path: string;
  statusCode: number;
  reason: string;
  timestampMs: number;
}

export interface PreviewNormalizedBounds {
  x: number;
  y: number;
  w: number;
  h: number;
}

export type PreviewStudioMode = 'live' | 'reference';

export interface PreviewReferenceSession {
  active?: boolean;
  session_id: string;
  target_url: string;
  target_origin: string;
  local_port: number;
  origin: string;
  url: string;
  bridge_token: string;
}

export interface PreviewElementStyles {
  widthPx?: number;
  heightPx?: number;
  color?: string;
  backgroundColor?: string;
  backgroundImage?: string;
  fontFamily?: string;
  fontSize?: string;
  fontWeight?: string;
  lineHeight?: string;
  letterSpacing?: string;
  borderRadius?: string;
  border?: string;
  padding?: string;
  boxShadow?: string;
  display?: string;
  gap?: string;
}

export interface PreviewInspectedElement {
  tag: string;
  selector: string;
  component: string;
  source: string;
  textSnippet: string;
  bounds: PreviewNormalizedBounds;
  isReference?: boolean;
  styles?: PreviewElementStyles;
}

export interface PreviewAnnotationStroke {
  points: Array<{ x: number; y: number }>;
  colorHex: string;
  strokeWidthFraction?: number;
}

export interface InputPart {
  type: 'text' | 'file_attachment' | 'image_attachment' | 'reference' | 'annotation' | 'voice_note';
  text?: string;
  path?: string;
  kind?: 'file' | 'image' | 'live' | 'reference';
  ref?: unknown;
  bounds?: PreviewNormalizedBounds;
  viewport?: string;
  url?: string;
  transcript?: string;
  audio_path?: string;
}

export interface NotificationClientConfig {
  in_app: boolean;
  os: boolean;
  on_turn_completed: boolean;
  on_turn_failed: boolean;
  on_decision_required: boolean;
  sound: boolean;
  custom_sound_path?: string;
  when_unfocused_only: boolean;
}

export interface DefaultModelChoice {
  model: string;
  effort?: string;
}

export interface SharedClientConfig {
  version: number;
  theme_mode: 'system' | 'dark' | 'light';
  dark_theme: string;
  light_theme: string;
  accent: string;
  lang: 'en' | 'vi';
  detail_mode: 'vibe' | 'tech';
  default_agent?: string;
  default_models?: Record<string, DefaultModelChoice>;
  notifications: NotificationClientConfig;
}

export interface DesktopKeybindings {
  palette: string;
  toggle_sidebar: string;
  toggle_inspector: string;
  toggle_terminal: string;
  toggle_preview: string;
  toggle_split_pane: string;
  toggle_mode: string;
  toggle_detail: string;
  zoom_in: string;
  zoom_out: string;
  zoom_reset: string;
}

export type UIStyle = 'glassy' | 'basic';
export type BackdropIntensity = 'off' | 'subtle' | 'vivid';

export interface DesktopClientConfig {
  zoom: number;
  ui_font: string;
  ui_font_size: number;
  mono_font: string;
  mono_font_size: number;
  terminal_font_size: number;
  chat_width: 'standard' | 'wide' | 'full';
  density: 'comfortable' | 'compact';
  editor?: EditorChoice;
  sidebar_position: 'left' | 'right';
  sidebar_open: boolean;
  inspector_open: boolean;
  inspector_tab: InspectorTab;
  terminal_open: boolean;
  transparent_composer: boolean;
  send_on_enter: boolean;
  show_topbar_usage: boolean;
  show_topbar_path: boolean;
  show_composer_hints: boolean;
  close_to_tray?: boolean;
  ui_style?: UIStyle;
  enhanced_effects?: boolean;
  backdrop_intensity?: BackdropIntensity;
  onboarding_completed?: boolean;
  user_goals?: string[];
  expanded_projects: string[];
  projects_collapsed?: boolean;
  pinned_threads?: string[];
  keybindings: DesktopKeybindings;
}

export interface ClientConfigBundle {
  config_dir: string;
  shared_exists: boolean;
  desktop_exists: boolean;
  tui_exists: boolean;
  shared: SharedClientConfig;
  desktop: DesktopClientConfig;
}

export interface ClientConfigPatch {
  shared?: Partial<SharedClientConfig>;
  desktop?: Partial<DesktopClientConfig>;
}

export interface PromptSnippet {
  name: string;
  title?: string;
  description?: string;
  body: string;
  tags?: string[];
  updated_at?: string;
}

export interface SnippetsResponse {
  version: number;
  snippets: PromptSnippet[];
  config_dir?: string;
}

export interface CloudAccountProfile {
  owner_id: string;
  email: string;
  display_name: string;
  hosts_count: number;
  ssh_keys_count: number;
  created_at?: string;
}

export interface LocalRelayLinkInfo {
  linked: boolean;
  control_url?: string;
  host_id?: string;
  host_name?: string;
  ssh_user?: string;
  ssh_host_pin?: string;
  config_path?: string;
}

export interface CloudAuthProviders {
  password: boolean;
  password_registration: boolean;
  google: boolean;
  github: boolean;
  registration_open: boolean;
}

export interface CloudStatusResponse {
  signed_in: boolean;
  default_server_url: string;
  server_url?: string;
  tls_pin?: string;
  account?: CloudAccountProfile;
  device_key_id?: string;
  device_key_fingerprint?: string;
  hosts: RelayDiscoveredHost[];
  hosts_error?: string;
  session_expired?: boolean;
  providers?: CloudAuthProviders;
  local_relay: LocalRelayLinkInfo;
}

export interface CloudLoginStatusResponse {
  status: 'idle' | 'pending' | 'approved' | 'denied' | 'expired' | 'error' | 'cancelled';
  server_url?: string;
  user_code?: string;
  verification_url?: string;
  expires_in?: number;
  browser_opened?: boolean;
  error?: string;
  cloud?: CloudStatusResponse;
}

export interface CloudHostLinkResponse {
  status: 'idle' | 'pending' | 'approved' | 'denied' | 'expired' | 'error' | 'cancelled';
  server_url?: string;
  auto_approved?: boolean;
  user_code?: string;
  verification_url?: string;
  expires_in?: number;
  browser_opened?: boolean;
  warnings?: string[];
  error?: string;
  local_relay: LocalRelayLinkInfo;
}

export interface DesktopUpdateCheck {
  current_version: string;
  latest_version: string;
  update_available: boolean;
  is_dev_build: boolean;
  prerelease: boolean;
  release_url: string;
  published_at?: string;
  release_notes?: string;
  asset_name?: string;
  asset_size?: number;
  platform: string;
  supported: boolean;
  available_formats?: string[];
  selected_format?: string;
}

export interface DesktopUpdateDownloadResult {
  version: string;
  asset_name: string;
  format: string;
  file_path: string;
  sha256: string;
  size: number;
  release_url?: string;
  install_hint: string;
}

export interface HostMcpServer {
  id: string;
  runtime: string;
  name: string;
  scope: string;
  transport: string;
  summary: string;
  enabled: boolean;
  mutable: boolean;
  immutable_reason?: string;
  source: string;
  has_env: boolean;
}

export interface HostSkillItem {
  id: string;
  name: string;
  dir_name: string;
  description: string;
  scope: string;
  scopes?: string[];
  enabled: boolean;
  mutable: boolean;
  immutable_reason?: string;
  symlink: boolean;
  source: string;
}

export interface HostExtensionsSnapshot {
  workspace: string;
  mcp_servers: HostMcpServer[];
  skills: HostSkillItem[];
  warnings?: string[];
}

export interface HostMcpToggleResult {
  item: HostMcpServer;
  mcp_servers: HostMcpServer[];
  note: string;
}

export interface HostSkillToggleResult {
  item: HostSkillItem;
  skills: HostSkillItem[];
  note: string;
}
