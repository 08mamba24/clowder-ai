import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/utils/api-client', () => ({ apiFetch: vi.fn() }));

import { apiFetch } from '@/utils/api-client';
import { DotConnectionDetail } from '../plugin-manager/DotConnectionDetail';

const mockApiFetch = vi.mocked(apiFetch);
function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });
}
async function flushEffects() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}
describe('dot family collaboration settings', () => {
  let container: HTMLDivElement, root: Root;
  beforeAll(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  });
  beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
    root = createRoot(container);
    mockApiFetch.mockReset();
  });
  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.restoreAllMocks();
  });
  afterAll(() => {
    delete (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT;
  });
  it('shows connected collaboration without a second housecat permission step or roster dependency', async () => {
    mockApiFetch.mockImplementation(async (url) => {
      if (url === '/api/plugins/chatgpt-dot/connection')
        return json({
          installed: true,
          paired: true,
          subscription: 'active',
          revoked: false,
          replyAt: Date.now(),
          imageAt: null,
          endpointUrl: null,
          allowedCatIds: [],
        });
      if (url === '/api/plugins/chatgpt-dot/test') return json({ tests: [] });
      return json({}, 503);
    });
    await act(async () => root.render(<DotConnectionDetail installed />));
    await flushEffects();
    expect(container.textContent).toContain('收到过真实回复');
    expect(container.textContent).not.toContain('获准召唤的家猫');
    expect(container.querySelectorAll('input[type="checkbox"]')).toHaveLength(0);
    expect(container.querySelector('[role="group"][aria-label="dot 连接操作"]')).toBeNull();
    expect(mockApiFetch.mock.calls.some(([url]) => url === '/api/cats')).toBe(false);
    expect(mockApiFetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
  });

  it('groups compact actions while preserving prepare, test, confirmation and result semantics', async () => {
    const state = {
      installed: true,
      paired: true,
      subscription: 'active',
      endpointUrl: 'https://mcp.example/mcp',
      revoked: false,
      replyAt: 1,
      imageAt: null,
    };
    const changed = vi.fn();
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    mockApiFetch.mockImplementation(async (url) => {
      if (url === '/api/plugins/chatgpt-dot/connection') return json(state);
      if (url === '/api/plugins/chatgpt-dot/prepare')
        return json({ ...state, instructions: 'Original dot subscription' });
      if (url === '/api/plugins/chatgpt-dot/test')
        return json({
          tests: [{ eventId: 'a', threadId: 'original-a', receivedAt: 1, readAt: 1, replyMessageId: 'reply-a' }],
        });
      if (url === '/api/plugins/chatgpt-dot/disconnect') return json({});
      return json({}, 404);
    });
    await act(async () =>
      root.render(<DotConnectionDetail installed compact secondaryAction onStateChanged={changed} />),
    );
    await flushEffects();
    const group = container.querySelector('[role="group"][aria-label="dot 连接操作"]');
    expect(group, 'the three existing actions share one responsive group').not.toBeNull();
    if (!group) throw new Error('Missing dot action group');
    const buttons = [...group.querySelectorAll<HTMLButtonElement>('button')];
    expect(buttons.map((button) => button.textContent)).toEqual(['查看订阅说明', '重新检查往返', '断开这只 dot']);
    expect(container.querySelector('table a')?.getAttribute('href')).toBe('/thread/original-a');
    expect(mockApiFetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
    await act(async () => buttons[0]?.click());
    expect(mockApiFetch).toHaveBeenCalledWith(
      '/api/plugins/chatgpt-dot/prepare',
      expect.objectContaining({ method: 'POST', body: JSON.stringify({ reconnect: false }) }),
    );
    expect(container.textContent).toContain('Original dot subscription');
    await act(async () => buttons[1]?.click());
    expect(mockApiFetch).toHaveBeenCalledWith(
      '/api/plugins/chatgpt-dot/test',
      expect.objectContaining({ method: 'POST', body: '{}' }),
    );
    expect(changed).toHaveBeenCalledTimes(1);
    await act(async () => buttons[2]?.click());
    expect(
      mockApiFetch.mock.calls.some(
        ([url, init]) => url === '/api/plugins/chatgpt-dot/disconnect' && init?.method === 'POST',
      ),
    ).toBe(false);
    confirm.mockReturnValue(true);
    await act(async () => buttons[2]?.click());
    expect(mockApiFetch).toHaveBeenCalledWith('/api/plugins/chatgpt-dot/disconnect', { method: 'POST' });
    confirm.mockRestore();
  });

  it.each([
    {
      paired: false,
      subscription: 'absent',
      endpointUrl: null,
      revoked: false,
      count: 1,
      prepareDisabled: false,
      testDisabled: undefined,
    },
    {
      paired: true,
      subscription: 'expired',
      endpointUrl: null,
      revoked: false,
      count: 3,
      prepareDisabled: false,
      testDisabled: true,
    },
    {
      paired: true,
      subscription: 'expired',
      endpointUrl: 'https://mcp.example/mcp',
      revoked: false,
      count: 3,
      prepareDisabled: false,
      testDisabled: true,
    },
    {
      paired: true,
      subscription: 'absent',
      endpointUrl: 'https://mcp.example/mcp',
      revoked: true,
      count: 3,
      prepareDisabled: false,
      testDisabled: true,
    },
  ])('retains compact controls for $subscription / paired=$paired / revoked=$revoked', async (state) => {
    mockApiFetch.mockImplementation(async (url) =>
      url === '/api/plugins/chatgpt-dot/test'
        ? json({ tests: [] })
        : json({ ...state, installed: true, replyAt: null, imageAt: null }),
    );
    await act(async () => root.render(<DotConnectionDetail installed compact secondaryAction />));
    await flushEffects();
    const buttons = [...container.querySelectorAll<HTMLButtonElement>('[role="group"] button')];
    expect(buttons).toHaveLength(state.count);
    expect(buttons[0]?.disabled).toBe(state.prepareDisabled);
    if (state.testDisabled !== undefined) expect(buttons[1]?.disabled).toBe(state.testDisabled);
    expect(mockApiFetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
  });

  it('keeps every compact action disabled during prepare and restores the retained state on failure', async () => {
    const state = {
      installed: true,
      paired: true,
      subscription: 'active',
      endpointUrl: 'https://mcp.example/mcp',
      revoked: false,
      replyAt: 1,
      imageAt: null,
    };
    let finish: ((response: Response) => void) | undefined;
    const prepared = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    mockApiFetch.mockImplementation(async (url) => {
      if (url === '/api/plugins/chatgpt-dot/prepare') return prepared;
      return url === '/api/plugins/chatgpt-dot/test' ? json({ tests: [] }) : json(state);
    });
    await act(async () => root.render(<DotConnectionDetail installed compact secondaryAction />));
    await flushEffects();
    const buttons = [...container.querySelectorAll<HTMLButtonElement>('[role="group"] button')];
    await act(async () => buttons[0]?.click());
    expect(buttons).toHaveLength(3);
    expect(buttons.every((button) => button.disabled)).toBe(true);
    await act(async () => finish?.(json({ error: 'Prepare failed' }, 503)));
    expect(container.querySelector('[role="alert"]')?.textContent).toBe('Prepare failed');
    expect(container.textContent).toContain('已验证');
    expect(buttons.every((button) => !button.disabled)).toBe(true);
  });

  it('prepares and copies dot instructions when no public address is configured', async () => {
    const state = {
      installed: true,
      paired: false,
      subscription: 'absent',
      endpointUrl: null,
      revoked: false,
      replyAt: null,
      imageAt: null,
    };
    const instructions = `订阅猫咖的 dot.summoned 事件，attempt_id 为 7f0f4d6c-1f3e-4c9a-9a3b-2d4e6f8a0b1c，pairing_code 为 ${'a1'.repeat(16)}。收到召唤后读取原消息，并在原对话回复；不另行通知我。`;
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    mockApiFetch.mockImplementation(async (url) =>
      url === '/api/plugins/chatgpt-dot/prepare' ? json({ ...state, instructions }) : json(state),
    );
    try {
      await act(async () => root.render(<DotConnectionDetail installed compact secondaryAction />));
      await flushEffects();
      const buttons = [...container.querySelectorAll<HTMLButtonElement>('[role="group"] button')];
      expect(buttons).toHaveLength(1);
      expect(buttons[0]?.textContent).toBe('准备订阅说明');
      expect(buttons[0]?.disabled).toBe(false);
      expect(container.textContent).not.toContain('云端连接地址尚未配置');
      await act(async () => buttons[0]?.click());
      await flushEffects();
      expect(mockApiFetch).toHaveBeenCalledWith(
        '/api/plugins/chatgpt-dot/prepare',
        expect.objectContaining({ method: 'POST', body: JSON.stringify({ reconnect: false }) }),
      );
      expect(container.textContent).toContain(instructions);
      expect(container.textContent).not.toContain('复制插件地址');
      const copy = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((button) =>
        button.textContent?.includes('复制订阅说明'),
      );
      await act(async () => copy?.click());
      expect(writeText).toHaveBeenCalledWith(instructions);
      expect(container.textContent).toContain('说明已复制');
      expect(container.querySelector('[role="alert"]')).toBeNull();
      // Holding instructions changes neither the pairing state nor the round-trip gate.
      expect(container.textContent).toContain('等待目标 dot 订阅');
      expect(container.querySelectorAll('[role="group"] button')).toHaveLength(1);
    } finally {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it('reports a refused copy instead of claiming the instructions were copied', async () => {
    const state = {
      installed: true,
      paired: false,
      subscription: 'absent',
      endpointUrl: null,
      revoked: false,
      replyAt: null,
      imageAt: null,
    };
    const writeText = vi.fn(async () => {
      throw new DOMException('denied', 'NotAllowedError');
    });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    mockApiFetch.mockImplementation(async (url) =>
      url === '/api/plugins/chatgpt-dot/prepare' ? json({ ...state, instructions: '被拒绝复制的说明' }) : json(state),
    );
    try {
      await act(async () => root.render(<DotConnectionDetail installed compact secondaryAction />));
      await flushEffects();
      await act(async () => container.querySelector<HTMLButtonElement>('[role="group"] button')?.click());
      const copy = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((button) =>
        button.textContent?.includes('复制订阅说明'),
      );
      await act(async () => copy?.click());
      expect(container.textContent).not.toContain('说明已复制');
      expect(container.querySelector('[role="alert"]')?.textContent).toBe(
        '复制失败，请在当前设备允许剪贴板访问后重试。',
      );
    } finally {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it.each([
    {
      path: 'a never-paired attempt expires',
      paired: false,
      subscription: 'absent',
      prepare: '准备订阅说明',
      reconnect: false,
    },
    {
      path: 'a paired subscription expires',
      paired: true,
      subscription: 'expired',
      prepare: '查看订阅说明',
      reconnect: true,
    },
  ] as const)('requires a fresh copy when re-issued instructions replace the copied ones: $path', async ({
    paired,
    subscription,
    prepare,
    reconnect,
  }) => {
    const issued = [
      `订阅猫咖的 dot.summoned 事件，attempt_id 为 5b1e7c30-9a2d-4f6b-8e3d-1c0a9f7e2b44，pairing_code 为 ${'a1'.repeat(16)}。收到召唤后读取原消息，并在原对话回复；不另行通知我。`,
      `订阅猫咖的 dot.summoned 事件，attempt_id 为 0d4c8f62-3e7a-4b15-9c6f-7a2e5d8b1f30，pairing_code 为 ${'b2'.repeat(16)}。收到召唤后读取原消息，并在原对话回复；不另行通知我。`,
    ];
    let generation = 0;
    let clipboard = '';
    const writeText = vi.fn(async (text: string) => {
      clipboard = text;
    });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    mockApiFetch.mockImplementation(async (url) => {
      if (url === '/api/plugins/chatgpt-dot/test') return json({ tests: [] });
      if (url === '/api/plugins/chatgpt-dot/prepare') {
        generation += 1;
        return json({
          installed: true,
          paired,
          subscription,
          endpointUrl: null,
          revoked: false,
          replyAt: null,
          imageAt: null,
          attemptId: `attempt-${generation}`,
          instructions: issued[generation - 1],
        });
      }
      // A re-issued attempt is unpaired again until the dot subscribes.
      return json({
        installed: true,
        endpointUrl: null,
        revoked: false,
        replyAt: null,
        imageAt: null,
        ...(generation >= 2 ? { paired: false, subscription: 'absent' } : { paired, subscription }),
        attemptId: generation ? `attempt-${generation}` : null,
      });
    });
    const button = (label: string) =>
      Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((item) => item.textContent === label);
    const click = async (label: string) => {
      const element = button(label);
      expect(element, label).toBeDefined();
      await act(async () => element?.click());
      await flushEffects();
    };
    try {
      await act(async () => root.render(<DotConnectionDetail installed compact secondaryAction />));
      await flushEffects();
      await click(prepare);
      await click('复制订阅说明');
      expect(clipboard).toBe(issued[0]);
      expect(button('说明已复制')).toBeDefined();
      // The pairing code expires and the service issues a second attempt.
      await click(prepare);
      expect(container.textContent).toContain(issued[1]);
      const prepares = mockApiFetch.mock.calls.filter(([url]) => url === '/api/plugins/chatgpt-dot/prepare');
      expect(prepares).toHaveLength(2);
      expect(prepares[1]?.[1]?.body).toBe(JSON.stringify({ reconnect }));
      // The clipboard still holds the expired code; the label must not claim otherwise.
      expect(clipboard).toBe(issued[0]);
      expect(button('说明已复制'), 'the re-issued instructions were never copied').toBeUndefined();
      await click('复制订阅说明');
      expect(clipboard).toBe(issued[1]);
      expect(writeText).toHaveBeenCalledTimes(2);
      expect(button('说明已复制')).toBeDefined();
    } finally {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });
});
