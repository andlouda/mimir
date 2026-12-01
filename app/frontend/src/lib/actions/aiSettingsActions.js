import { get } from 'svelte/store';
import { normalizeAIToolFlowConfig, listToText, textToList } from '../ai/configHelpers.js';
import {
  aiProviders,
  aiSettings,
  aiToolFlowConfig,
  aiToolFlowLists,
  devopsPrePromptExample,
  immutableAIToolGuardrails,
  showAISettings,
} from '../stores/aiStore.js';
import { errorMessage, showAIMenu } from '../stores/uiStore.js';
import { aiPanelState } from '../stores/aiStore.js';
import { activeTerminalId, terminals } from '../stores/terminalStore.js';
import { backend as app, optional } from '../backend.js';

export function syncAIToolFlowListsFromConfig() {
  const config = get(aiToolFlowConfig);
  aiToolFlowLists.set({
    includeCategories: listToText(config.toolFilter.includeCategories),
    excludeCategories: listToText(config.toolFilter.excludeCategories),
    includeToolIds: listToText(config.toolFilter.includeToolIds),
    excludeToolIds: listToText(config.toolFilter.excludeToolIds),
  });
}

export function applyAIToolFlowListsToConfig() {
  const config = get(aiToolFlowConfig);
  const lists = get(aiToolFlowLists);
  aiToolFlowConfig.set({
    ...config,
    prompt: {
      ...config.prompt,
      maxTerminalContext: Number(config.prompt.maxTerminalContext) || 12000,
    },
    toolFilter: {
      includeCategories: textToList(lists.includeCategories),
      excludeCategories: textToList(lists.excludeCategories),
      includeToolIds: textToList(lists.includeToolIds),
      excludeToolIds: textToList(lists.excludeToolIds),
    },
  });
}

export function getEffectiveAIToolPrePrompt() {
  const configured = get(aiToolFlowConfig)?.prompt?.prePrompt?.trim();
  return configured || 'You are a terminal automation assistant.';
}

export function getAIToolPromptPreview() {
  const config = get(aiToolFlowConfig);
  const stableIdInstruction = 'Use only the provided tools and refer to them by the exact stable tool id.';
  const selectionShape = '{"toolId":"...","variables":{"Param":"value"},"reason":"..."}';

  return [
    getEffectiveAIToolPrePrompt(),
    '',
    immutableAIToolGuardrails,
    '',
    `Choose the single best registered tool to execute for the user's goal. ${stableIdInstruction} Fill required parameters when possible. If no tool fits, return an empty toolId.`,
    'Return strictly valid JSON with this shape and nothing else:',
    selectionShape,
    '',
    'Terminal type: <active terminal type>',
    'Terminal name: <active terminal name>',
    'Recent terminal output:',
    config.prompt.includeTerminalOutput ? '<trimmed terminal output>' : '<omitted by config>',
    '',
    'User goal:',
    '<goal>',
    '',
    'Available tools:',
    '<tool list derived from current filters>',
  ].join('\n');
}

export function setDevOpsPrePromptExample() {
  const config = get(aiToolFlowConfig);
  aiToolFlowConfig.set({
    ...config,
    prompt: {
      ...config.prompt,
      prePrompt: devopsPrePromptExample,
    },
  });
}

export function getEditablePromptIntroPreview() {
  const configured = get(aiToolFlowConfig)?.prompt?.prePrompt?.trim();
  return configured || devopsPrePromptExample;
}

export function isUsingDefaultPromptIntroPreview() {
  return !get(aiToolFlowConfig)?.prompt?.prePrompt?.trim();
}

export async function loadAIProviders() {
  try {
    const raw = await app()['GetAIProvidersJSON']();
    aiProviders.set(JSON.parse(raw));
  } catch (error) {
    console.error('Failed to load AI providers:', error);
    aiProviders.set([]);
  }
}

function normalizeAISettingsFromBackend(raw) {
  const parsed = JSON.parse(raw);
  // The backend redacts the key; make sure the store never carries one after
  // a round-trip, regardless of what the payload contained.
  return { ...parsed, apiKey: '', clearApiKey: false, hasApiKey: !!parsed.hasApiKey };
}

export async function loadAISettingsConfig() {
  aiSettings.set(normalizeAISettingsFromBackend(await app()['GetAISettingsJSON']()));
  aiToolFlowConfig.set(normalizeAIToolFlowConfig(JSON.parse(await app()['GetAIToolFlowConfigJSON']())));
  syncAIToolFlowListsFromConfig();
}

export async function openAISettings() {
  await loadAIProviders();
  syncAIToolFlowListsFromConfig();
  showAISettings.set(true);
  showAIMenu.set(false);
}

export function closeAISettings() {
  // Drop any key typed but not saved so it does not linger in the store.
  aiSettings.update((settings) => ({ ...settings, apiKey: '', clearApiKey: false }));
  showAISettings.set(false);
}

export function clearAIApiKey() {
  aiSettings.update((settings) => ({ ...settings, apiKey: '', clearApiKey: true }));
}

export function toggleAIMenu() {
  showAIMenu.update((value) => !value);
}

export function applyAISettingsDefaults(provider) {
  const providers = get(aiProviders);
  const settings = get(aiSettings);
  const desc = providers.find((p) => p.id === provider);
  if (!desc) return;

  const otherModelDefaults = providers.filter((p) => p.id !== provider).map((p) => p.defaultModel).filter(Boolean);
  const otherUrlDefaults = providers.filter((p) => p.id !== provider).map((p) => p.defaultBaseUrl).filter(Boolean);
  aiSettings.set({
    ...settings,
    model: !settings.model || otherModelDefaults.includes(settings.model) ? desc.defaultModel : settings.model,
    baseUrl: !settings.baseUrl || otherUrlDefaults.includes(settings.baseUrl) ? desc.defaultBaseUrl : settings.baseUrl,
  });
}

// testAISettings sends one fixed prompt with the values in the dialog, saved
// or not, and returns what the backend reports. A failed test is a result
// ({ ok: false, error }), never a thrown error, so the dialog can show it.
export async function testAISettings() {
  const call = optional('TestAISettingsJSON');
  if (!call) return { ok: false, error: 'unavailable' };
  try {
    return JSON.parse(await call(JSON.stringify(get(aiSettings))));
  } catch (error) {
    return { ok: false, error: String(error?.message || error) };
  }
}

export async function saveAISettings() {
  try {
    applyAIToolFlowListsToConfig();
    const saved = normalizeAISettingsFromBackend(await app()['UpdateAISettingsJSON'](JSON.stringify(get(aiSettings))));
    aiSettings.set(saved);
    const savedFlowConfig = JSON.parse(await app()['UpdateAIToolFlowConfigJSON'](JSON.stringify(get(aiToolFlowConfig))));
    aiToolFlowConfig.set(normalizeAIToolFlowConfig(savedFlowConfig));
    syncAIToolFlowListsFromConfig();
    showAISettings.set(false);
    errorMessage.set('');
  } catch (error) {
    errorMessage.set(`Failed to save AI settings: ${error.message || error}`);
  }
}

// Opens the AI action panel for the active terminal in the given mode.
export function openAIPanel(mode) {
  const id = get(activeTerminalId);
  if (id === null) {
    errorMessage.set('Please select a terminal first.');
    return;
  }
  const activeTerminal = get(terminals).find((t) => t.id === id);
  if (!activeTerminal) {
    errorMessage.set('Active terminal not found.');
    return;
  }
  aiPanelState.set({
    mode,
    terminalId: activeTerminal.id,
    terminalType: activeTerminal.type,
    terminalName: activeTerminal.name,
    goal: '',
    result: '',
    loading: false,
  });
  showAIMenu.set(false);
}
