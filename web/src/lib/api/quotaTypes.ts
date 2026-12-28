export interface InboxQuotaPoolMember {
  agentId: string;
  agentName: string;
  exhausted: boolean;
  resetAt?: string;
  reason?: string;
  deferredCount?: number;
}

export interface InboxQuotaPool {
  pool: string;
  label: string;
  memberCount: number;
  exhaustedCount: number;
  deferredCount: number;
  members: InboxQuotaPoolMember[];
  resetAt?: string;
  summary: string;
  topicId?: string;
  updatedAt: string;
}
