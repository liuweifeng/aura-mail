import type {
  AIProviderConfig,
  AIRoutingConfig,
  BehaviorPreferences,
  EmailItem,
  MailAccount,
  MCPAuditLog,
  MCPConfig,
  NavView,
  NoiseGroup,
  PrivacyGuardrails,
} from '../types';
import { isMyGo } from 'mygo-runtime';
import { WorkspaceStore } from '../../mygo';
import {
  mergeThreadGroupingPreference,
  parseThreadGroupingPreference,
} from './workspacePreferences';

const STORAGE_KEY = 'aura-mail:workspace:v1';

export interface WorkspaceSnapshot {
  version: 1;
  activeView: NavView;
  activeAccountId: string;
  accounts: MailAccount[];
  emails: EmailItem[];
  noiseGroups: NoiseGroup[];
  providers: AIProviderConfig[];
  routing: AIRoutingConfig;
  privacy: PrivacyGuardrails;
  preferences: BehaviorPreferences;
  mcpConfig: MCPConfig;
  mcpLogs: MCPAuditLog[];
  /** 可选按会话聚合偏好，默认关闭（平铺列表）。筛选芯片不跨重启持久化。 */
  threadGrouping: boolean;
}

async function readWorkspaceRaw(): Promise<string | null> {
  if (isMyGo()) {
    return WorkspaceStore.load();
  }
  if (typeof window !== 'undefined') {
    return window.localStorage.getItem(STORAGE_KEY);
  }
  return null;
}

async function writeWorkspaceRaw(raw: string): Promise<void> {
  if (isMyGo()) {
    await WorkspaceStore.save(raw);
    return;
  }
  if (typeof window !== 'undefined') {
    window.localStorage.setItem(STORAGE_KEY, raw);
  }
}

export async function loadWorkspaceSnapshot(): Promise<WorkspaceSnapshot | null> {
  const raw = await readWorkspaceRaw();

  if (!raw) return null;
  try {
    const parsed: unknown = JSON.parse(raw);
    const snapshot = normalizeWorkspaceSnapshot(parsed);
    if (snapshot) return snapshot;
    // workspace.json 可能只保存了轻量偏好（如 threadGrouping），尚无旧版全量快照字段。
    if (
      parsed &&
      typeof parsed === 'object' &&
      !Array.isArray(parsed) &&
      !hasLegacySnapshotFields(parsed as Record<string, unknown>)
    ) {
      return null;
    }
    throw new Error('workspace snapshot has an unsupported shape');
  } catch (error) {
    if (error instanceof Error) throw error;
    throw new Error('workspace snapshot is invalid');
  }
}

export async function saveWorkspaceSnapshot(snapshot: WorkspaceSnapshot): Promise<void> {
  await writeWorkspaceRaw(JSON.stringify(snapshot));
}

export async function loadThreadGroupingPreference(): Promise<boolean> {
  try {
    return parseThreadGroupingPreference(await readWorkspaceRaw());
  } catch {
    return false;
  }
}

export async function saveThreadGroupingPreference(enabled: boolean): Promise<void> {
  let raw: string | null = null;
  try {
    raw = await readWorkspaceRaw();
  } catch {
    raw = null;
  }
  await writeWorkspaceRaw(mergeThreadGroupingPreference(raw, enabled));
}

function hasLegacySnapshotFields(value: Record<string, unknown>): boolean {
  return [
    'version',
    'activeView',
    'activeAccountId',
    'accounts',
    'emails',
    'noiseGroups',
    'providers',
    'routing',
    'privacy',
    'preferences',
    'mcpConfig',
    'mcpLogs',
  ].some((key) => key in value);
}

function normalizeWorkspaceSnapshot(value: unknown): WorkspaceSnapshot | null {
  if (!value || typeof value !== 'object') return null;
  const candidate = value as Partial<WorkspaceSnapshot>;
  const valid =
    candidate.version === 1 &&
    typeof candidate.activeView === 'string' &&
    typeof candidate.activeAccountId === 'string' &&
    Array.isArray(candidate.accounts) &&
    Array.isArray(candidate.emails) &&
    Array.isArray(candidate.noiseGroups) &&
    Array.isArray(candidate.providers) &&
    !!candidate.routing &&
    !!candidate.privacy &&
    !!candidate.preferences &&
    !!candidate.mcpConfig &&
    Array.isArray(candidate.mcpLogs);
  if (!valid) return null;
  return {
    ...(candidate as WorkspaceSnapshot),
    threadGrouping: candidate.threadGrouping === true,
  };
}
