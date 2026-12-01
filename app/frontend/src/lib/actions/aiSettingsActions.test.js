import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { get } from 'svelte/store';
import {
  aiProviders,
  aiSettings,
  aiToolFlowConfig,
  aiToolFlowLists,
  defaultAISettings,
  defaultAIToolFlowConfig,
  defaultAIToolFlowLists,
  showAISettings,
} from '../stores/aiStore.js';
import { errorMessage, showAIMenu } from '../stores/uiStore.js';
import {
  applyAISettingsDefaults,
  clearAIApiKey,
  closeAISettings,
  getAIToolPromptPreview,
  loadAISettingsConfig,
  openAISettings,
  saveAISettings,
  setDevOpsPrePromptExample,
  syncAIToolFlowListsFromConfig,
  testAISettings,
} from './aiSettingsActions.js';

beforeEach(() => {
  globalThis.window = {
    go: {
      main: {
        App: {
          GetAIProvidersJSON: vi.fn(),
          GetAISettingsJSON: vi.fn(),
          GetAIToolFlowConfigJSON: vi.fn(),
          UpdateAISettingsJSON: vi.fn(),
          UpdateAIToolFlowConfigJSON: vi.fn(),
        },
      },
    },
  };
});

afterEach(() => {
  aiProviders.set([]);
  aiSettings.set({ ...defaultAISettings });
  aiToolFlowConfig.set({
    ...defaultAIToolFlowConfig,
    prompt: { ...defaultAIToolFlowConfig.prompt },
    toolFilter: { ...defaultAIToolFlowConfig.toolFilter },
    approval: { ...defaultAIToolFlowConfig.approval },
    execution: { ...defaultAIToolFlowConfig.execution },
  });
  aiToolFlowLists.set({ ...defaultAIToolFlowLists });
  showAISettings.set(false);
  showAIMenu.set(false);
  errorMessage.set('');
  vi.clearAllMocks();
  delete globalThis.window;
});

describe('ai settings actions', () => {
  test('syncs tool filter lists from config', () => {
    aiToolFlowConfig.update((config) => ({
      ...config,
      toolFilter: { ...config.toolFilter, includeCategories: ['Docker'], excludeToolIds: ['danger'] },
    }));

    syncAIToolFlowListsFromConfig();

    expect(get(aiToolFlowLists).includeCategories).toBe('Docker');
    expect(get(aiToolFlowLists).excludeToolIds).toBe('danger');
  });

  test('loads settings and flow config from backend', async () => {
    window.go.main.App.GetAISettingsJSON.mockResolvedValue(JSON.stringify({ provider: 'ollama', model: 'qwen', baseUrl: 'http://localhost', apiKey: '' }));
    window.go.main.App.GetAIToolFlowConfigJSON.mockResolvedValue(JSON.stringify(defaultAIToolFlowConfig));

    await loadAISettingsConfig();

    expect(get(aiSettings).provider).toBe('ollama');
    expect(get(aiToolFlowConfig).prompt.requireStableToolId).toBe(true);
  });

  test('opens settings after loading providers', async () => {
    window.go.main.App.GetAIProvidersJSON.mockResolvedValue(JSON.stringify([{ id: 'openai', defaultModel: 'gpt', defaultBaseUrl: 'https://api' }]));
    showAIMenu.set(true);

    await openAISettings();

    expect(get(aiProviders)).toHaveLength(1);
    expect(get(showAISettings)).toBe(true);
    expect(get(showAIMenu)).toBe(false);
  });

  test('applies provider defaults without clearing custom values', () => {
    aiProviders.set([
      { id: 'openai', defaultModel: 'gpt-5', defaultBaseUrl: 'https://api.openai.test' },
      { id: 'ollama', defaultModel: 'qwen', defaultBaseUrl: 'http://localhost:11434' },
    ]);
    aiSettings.set({ provider: 'ollama', model: 'gpt-5', baseUrl: 'https://custom.test', apiKey: 'k' });

    applyAISettingsDefaults('ollama');

    expect(get(aiSettings).model).toBe('qwen');
    expect(get(aiSettings).baseUrl).toBe('https://custom.test');
  });

  test('builds prompt preview from config', () => {
    setDevOpsPrePromptExample();

    expect(getAIToolPromptPreview()).toContain('Use only registered tool IDs');
    expect(getAIToolPromptPreview()).toContain('Available tools');
  });

  test('never keeps an API key in the store after loading from the backend', async () => {
    // Even if a (buggy or old) backend returned a key, the store must drop it.
    window.go.main.App.GetAISettingsJSON.mockResolvedValue(JSON.stringify({ provider: 'openai', model: 'm', baseUrl: '', apiKey: 'leaked', hasApiKey: true }));
    window.go.main.App.GetAIToolFlowConfigJSON.mockResolvedValue(JSON.stringify(defaultAIToolFlowConfig));

    await loadAISettingsConfig();

    expect(get(aiSettings).apiKey).toBe('');
    expect(get(aiSettings).hasApiKey).toBe(true);
  });

  test('sends a newly typed key once and clears it from the store after save', async () => {
    window.go.main.App.UpdateAISettingsJSON.mockResolvedValue(JSON.stringify({ provider: 'openai', model: 'm', baseUrl: '', hasApiKey: true }));
    window.go.main.App.UpdateAIToolFlowConfigJSON.mockImplementation(async (payload) => payload);
    aiSettings.set({ ...defaultAISettings, apiKey: 'sk-new' });

    await saveAISettings();

    const sent = JSON.parse(window.go.main.App.UpdateAISettingsJSON.mock.calls[0][0]);
    expect(sent.apiKey).toBe('sk-new');
    expect(get(aiSettings).apiKey).toBe('');
    expect(get(aiSettings).hasApiKey).toBe(true);
  });

  test('clear request is sent to the backend and typed keys are dropped on close', () => {
    aiSettings.set({ ...defaultAISettings, apiKey: 'typed', hasApiKey: true });
    clearAIApiKey();
    expect(get(aiSettings).clearApiKey).toBe(true);
    expect(get(aiSettings).apiKey).toBe('');

    aiSettings.set({ ...defaultAISettings, apiKey: 'typed-but-not-saved' });
    closeAISettings();
    expect(get(aiSettings).apiKey).toBe('');
  });

  test('saves settings and flow config', async () => {
    window.go.main.App.UpdateAISettingsJSON.mockImplementation(async (payload) => payload);
    window.go.main.App.UpdateAIToolFlowConfigJSON.mockImplementation(async (payload) => payload);
    showAISettings.set(true);

    await saveAISettings();

    expect(window.go.main.App.UpdateAISettingsJSON).toHaveBeenCalled();
    expect(window.go.main.App.UpdateAIToolFlowConfigJSON).toHaveBeenCalled();
    expect(get(showAISettings)).toBe(false);
    expect(get(errorMessage)).toBe('');
  });
});

describe('testAISettings', () => {
  test('sends the dialog values and returns the backend result without saving', async () => {
    window.go.main.App.TestAISettingsJSON = vi.fn().mockResolvedValue(JSON.stringify({ ok: true, durationMs: 12, reply: 'OK' }));
    aiSettings.set({ ...defaultAISettings, provider: 'openai_compatible', model: 'qwen', baseUrl: 'http://gpu:8000/v1', apiKeyHeader: 'X-API-Key' });

    const result = await testAISettings();

    expect(result).toEqual({ ok: true, durationMs: 12, reply: 'OK' });
    const sent = JSON.parse(window.go.main.App.TestAISettingsJSON.mock.calls[0][0]);
    expect(sent.model).toBe('qwen');
    expect(sent.apiKeyHeader).toBe('X-API-Key');
    expect(window.go.main.App.UpdateAISettingsJSON).not.toHaveBeenCalled();
  });

  test('turns a thrown backend error and a missing method into a failed result', async () => {
    expect(await testAISettings()).toEqual({ ok: false, error: 'unavailable' });
    window.go.main.App.TestAISettingsJSON = vi.fn().mockRejectedValue(new Error('rate limited'));
    expect(await testAISettings()).toEqual({ ok: false, error: 'rate limited' });
  });
});
