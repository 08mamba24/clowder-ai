import { describe, expect, it } from 'vitest';
import type { CatData } from '@/hooks/useCatData';
import { type HubCatEditorDraft, initialState } from '../hub-cat-editor.model';
import { buildCatPayload, buildMemberPatchPayload } from '../hub-cat-editor.payload';
import { defaultMcpSupportForClient } from '../hub-cat-editor.protocols';

/**
 * Qoder/ZCode member parity (2026-12-12): Qoder is an ordinary member, so the
 * Hub create form, the create payload and the API route must all seed family
 * MCP as enabled. Astra 6.3's review also found the explicit off-switch
 * unreachable: a legacy `mcpSupport: false` without provenance was rejected by
 * the service factory, but saving the member with the switch still off produced
 * an empty payload and no PATCH.
 */

function qoderCat(overrides: Partial<CatData> = {}): CatData {
  return {
    id: 'qoder',
    name: 'qoder',
    displayName: '俄罗斯蓝猫 Qoder',
    clientId: 'qoder',
    carrier: 'cli',
    defaultModel: 'Qwen4-Max',
    color: { primary: '#7A8BA6', secondary: '#E4EAF2' },
    mentionPatterns: ['@qoder'],
    avatar: '/avatars/default.png',
    roleDescription: 'Qwen 家族成员',
    personality: '',
    mcpSupport: false,
    ...overrides,
  } as CatData;
}

describe('Qoder member MCP defaults', () => {
  it('seeds the create form and payload as enabled, like the cat-template variant', () => {
    expect(defaultMcpSupportForClient('qoder')).toBe(true);
    expect(defaultMcpSupportForClient('acp')).toBe(true);
    const draft = { clientId: 'qoder', defaultModel: 'Qwen4-Max' } as HubCatEditorDraft;
    const form = initialState(null, draft);
    expect(form.mcpSupport).toBe(true);
    const payload = buildCatPayload(form, null) as Record<string, unknown>;
    expect(payload.mcpSupport).toBe(true);
  });

  it('keeps an explicit off during creation', () => {
    const draft = { clientId: 'qoder', defaultModel: 'Qwen4-Max' } as HubCatEditorDraft;
    const form = { ...initialState(null, draft), mcpSupport: false };
    const payload = buildCatPayload(form, null) as Record<string, unknown>;
    expect(payload.mcpSupport).toBe(false);
  });

  it('makes the legacy explicit-off operation reachable without enabling anything', () => {
    const cat = qoderCat();
    const form = initialState(cat);
    expect(form.mcpSupport).toBe(false);
    const payload = buildMemberPatchPayload(form, cat) as Record<string, unknown>;
    expect(payload).toEqual({ mcpSupport: false });
  });

  it('keeps a persisted explicit off off on later saves', () => {
    const cat = qoderCat({ mcpSupport: false });
    const form = initialState(cat);
    const payload = buildMemberPatchPayload(form, cat) as Record<string, unknown>;
    expect(payload.mcpSupport).toBe(false);
  });

  it('does not turn an unchanged off into an explicit decision for non-Qoder members', () => {
    const cat = qoderCat({ id: 'other-member', clientId: 'anthropic', mcpSupport: false });
    const form = initialState(cat);
    expect(buildMemberPatchPayload(form, cat)).toEqual({});
  });
});
