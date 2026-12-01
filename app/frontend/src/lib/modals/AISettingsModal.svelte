<script>
  import { modalFocus } from '../actions/modalFocus.js';
  // Presentational AI Settings modal. Logic stays in the parent; the three
  // config objects are two-way bound, actions are forwarded via callbacks.
  // All styles (shared modal + AI-settings classes) come from the global CSS.
  import { t } from '../i18n.js';

  export let settings;             // aiSettings (bind)
  export let flow;                 // aiToolFlowConfig (bind)
  export let lists;                // aiToolFlowLists (bind)
  export let providers = [];       // AIProviderDescriptor[] from the backend registry
  export let promptPreview = '';   // derived: getAIToolPromptPreview()
  export let onClose = () => {};
  export let onSave = () => {};
  export let onProviderChange = () => {};
  export let onUseDevOpsExample = () => {};
  export let onClearApiKey = () => {};
  export let onTest = null;        // async () => result of the connection test

  let testing = false;
  let testResult = null;
  // A result describes the values it was run with; once they change it no
  // longer says anything about what is in the dialog.
  let testedWith = '';
  $: testKey = JSON.stringify([settings.provider, settings.model, settings.baseUrl, settings.apiKey, settings.apiKeyHeader, settings.clearApiKey]);
  $: if (testResult && testKey !== testedWith) testResult = null;

  // The model names the server offered at the last test. They belong to a
  // server, not to the chosen model: picking one keeps the list, another
  // provider or address drops it.
  let models = [];
  let modelsFor = '';
  $: serverKey = JSON.stringify([settings.provider, settings.baseUrl]);
  $: if (models.length && serverKey !== modelsFor) models = [];

  async function runTest() {
    if (!onTest || testing) return;
    testing = true;
    testResult = null;
    const key = testKey;
    const result = await onTest();
    testing = false;
    testedWith = key;
    testResult = result;
    if (Array.isArray(result?.models) && result.models.length) {
      models = result.models;
      modelsFor = serverKey;
    }
  }

  $: currentProvider = providers.find((p) => p.id === settings.provider) || null;
  $: showApiKey = !currentProvider || currentProvider.supportsApiKey !== false;
  $: apiKeyRequired = !!(currentProvider && currentProvider.requiresApiKey);
  $: modelPlaceholder = (currentProvider && currentProvider.defaultModel) || 'model name';
  $: urlPlaceholder = (currentProvider && currentProvider.defaultBaseUrl) || 'https://...';
</script>

<div
  class="modal-overlay"
  on:click={onClose}
  on:keydown={(e) => { if (e.key === 'Escape') onClose(); }}
  tabindex="0"
  role="button"
>
  <div
    class="template-prompt-modal"
    role="dialog" use:modalFocus={{ onEscape: onClose }}
    aria-modal="true"
    tabindex="-1"
    on:click|stopPropagation
    on:keydown|stopPropagation
  >
    <div class="template-prompt-header">
      <h3>{$t('aiSettings.title')}</h3>
      <button type="button" class="modal-close-button" on:click={onClose}>&#x2715;</button>
    </div>
    <p class="template-prompt-text">{$t('aiSettings.subtitle')}</p>
    <div class="template-prompt-fields">
      <div class="ai-settings-section">
        <h4>{$t('aiSettings.sections.provider')}</h4>
      </div>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.provider')}</span>
        <select bind:value={settings.provider} on:change={(e) => onProviderChange(e.target.value)}>
          {#each providers as p (p.id)}
            <option value={p.id}>{p.label}</option>
          {/each}
        </select>
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.model')}</span>
        <input type="text" bind:value={settings.model} placeholder={modelPlaceholder} />
        {#if models.length}
          <select
            class="ai-model-select"
            aria-label={$t('aiSettings.modelsAvailable', { n: models.length })}
            value={models.includes(settings.model) ? settings.model : ''}
            on:change={(e) => { if (e.target.value) settings.model = e.target.value; }}
          >
            <option value="">{$t('aiSettings.modelsAvailable', { n: models.length })}</option>
            {#each models as m (m)}
              <option value={m}>{m}</option>
            {/each}
          </select>
        {:else if onTest}
          <span class="field-hint">{$t('aiSettings.modelsHint')}</span>
        {/if}
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.apiUrl')}</span>
        <input type="text" bind:value={settings.baseUrl} placeholder={urlPlaceholder} />
      </label>
      {#if showApiKey}
        <label class="template-prompt-field">
          <span>{$t('aiSettings.apiKey')}{#if !apiKeyRequired} {$t('aiSettings.optional')}{/if}</span>
          <input
            type="password"
            autocomplete="off"
            bind:value={settings.apiKey}
            placeholder={settings.hasApiKey && !settings.clearApiKey ? $t('aiSettings.apiKeyStored') : (apiKeyRequired ? $t('aiSettings.apiKeyRequired') : $t('aiSettings.apiKeyOptional'))}
          />
          {#if settings.hasApiKey && !settings.clearApiKey}
            <span class="field-hint">
              {$t('aiSettings.apiKeyStoredHint')}
              <button type="button" class="modal-secondary-button" on:click={onClearApiKey}>{$t('aiSettings.apiKeyClear')}</button>
            </span>
          {:else if settings.clearApiKey}
            <span class="field-hint">{$t('aiSettings.apiKeyWillBeCleared')}</span>
          {/if}
        </label>
        <label class="template-prompt-field">
          <span>{$t('aiSettings.apiKeyHeader')} {$t('aiSettings.optional')}</span>
          <input type="text" autocomplete="off" spellcheck="false" bind:value={settings.apiKeyHeader} placeholder={$t('aiSettings.apiKeyHeaderPlaceholder')} />
          <span class="field-hint">{$t('aiSettings.apiKeyHeaderHint')}</span>
        </label>
      {/if}
      {#if onTest}
        <div class="template-prompt-field ai-test-row">
          <button type="button" class="modal-secondary-button" on:click={runTest} disabled={testing}>
            {testing ? $t('aiSettings.testRunning') : $t('aiSettings.test')}
          </button>
          <span class="field-hint">{$t('aiSettings.testHint')}</span>
          {#if testResult}
            <div class="ai-test-result" class:ok={testResult.ok} class:failed={!testResult.ok} role="status">
              <strong>{testResult.ok ? $t('aiSettings.testOk', { ms: testResult.durationMs }) : $t('aiSettings.testFailed')}</strong>
              {#if testResult.ok && testResult.reply}<div>{$t('aiSettings.testReply')}: {testResult.reply}</div>{/if}
              {#if !testResult.ok && testResult.error}<div class="ai-test-error">{testResult.error === 'unavailable' ? $t('aiSettings.testUnavailable') : testResult.error}</div>{/if}
              {#if testResult.modelUnknown}<div>{$t('aiSettings.modelUnknown', { model: testResult.model })}</div>{/if}
              {#if !testResult.model && models.length}<div>{$t('aiSettings.modelsPick', { n: models.length })}</div>{/if}
              {#if testResult.modelsError && testResult.endpoint}<div>{$t('aiSettings.modelsUnavailable')}</div>{/if}
              {#if testResult.endpoint}<div>{$t('aiSettings.testEndpoint')}: <code>{testResult.endpoint}</code></div>{/if}
              {#if testResult.endpoint}<div>{$t('aiSettings.testKey')}: {testResult.keySent ? testResult.keyHeader : $t('aiSettings.testNoKey')}</div>{/if}
            </div>
          {/if}
        </div>
      {/if}
      <div class="ai-settings-section">
        <h4>{$t('aiSettings.sections.prompt')}</h4>
      </div>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.prePrompt')}</span>
        <textarea
          bind:value={flow.prompt.prePrompt}
          placeholder={$t('aiSettings.prePromptPlaceholder')}
        ></textarea>
      </label>
      <div class="inline-action-row">
        <button type="button" class="modal-secondary-button" on:click={onUseDevOpsExample}>{$t('aiSettings.useDevOpsExample')}</button>
      </div>
      <p class="template-prompt-help">{$t('aiSettings.prePromptHelp')}</p>
      <details class="guardrail-preview">
        <summary>{$t('aiSettings.previewSummary')}</summary>
        <pre>{promptPreview}</pre>
      </details>
      <div class="ai-settings-grid">
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.prompt.requireStableToolId} disabled />
          <span>{$t('aiSettings.checkboxes.requireStableToolId')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.prompt.includeTerminalOutput} />
          <span>{$t('aiSettings.checkboxes.includeTerminalOutput')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.prompt.includeRisk} />
          <span>{$t('aiSettings.checkboxes.includeRisk')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.prompt.includeCategory} />
          <span>{$t('aiSettings.checkboxes.includeCategory')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.prompt.allowTemplateNameFallback} disabled />
          <span>{$t('aiSettings.checkboxes.allowTemplateNameFallback')}</span>
        </label>
      </div>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.maxContext')}</span>
        <input type="number" min="0" step="100" bind:value={flow.prompt.maxTerminalContext} />
      </label>
      <div class="ai-settings-section">
        <h4>{$t('aiSettings.sections.toolFilter')}</h4>
      </div>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.includeCategories')}</span>
        <input type="text" bind:value={lists.includeCategories} placeholder="Network, Kubernetes, AI" />
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.excludeCategories')}</span>
        <input type="text" bind:value={lists.excludeCategories} placeholder="Storage, Cleanup" />
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.includeToolIds')}</span>
        <input type="text" bind:value={lists.includeToolIds} placeholder="template:Ping Google, template:DNS Lookup" />
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.excludeToolIds')}</span>
        <input type="text" bind:value={lists.excludeToolIds} placeholder="template:Clean Temp Files" />
      </label>
      <div class="ai-settings-section">
        <h4>{$t('aiSettings.sections.approval')}</h4>
      </div>
      <div class="ai-settings-grid">
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.approval.respectStepFlag} disabled />
          <span>{$t('aiSettings.checkboxes.respectStepFlag')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.approval.requireApprovalForLow} />
          <span>{$t('aiSettings.checkboxes.approvalLow')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.approval.requireApprovalForMedium} disabled />
          <span>{$t('aiSettings.checkboxes.approvalMedium')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.approval.requireApprovalForHigh} disabled />
          <span>{$t('aiSettings.checkboxes.approvalHigh')}</span>
        </label>
      </div>
      <div class="ai-settings-section">
        <h4>{$t('aiSettings.sections.execution')}</h4>
      </div>
      <div class="ai-settings-grid">
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.execution.enabled} />
          <span>{$t('aiSettings.checkboxes.executionEnabled')}</span>
        </label>
        <label class="template-checkbox-field">
          <input type="checkbox" bind:checked={flow.execution.forceRequiresApproval} />
          <span>{$t('aiSettings.checkboxes.alwaysApproval')}</span>
        </label>
      </div>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.workflowMode')} <small class="experimental-label">{$t('aiSettings.experimental')}</small></span>
        <select bind:value={flow.execution.workflowMode}>
          <option value="assist">{$t('aiSettings.workflowModes.assist')}</option>
          <option value="approve">{$t('aiSettings.workflowModes.approve')}</option>
          <option value="auto">{$t('aiSettings.workflowModes.auto')}</option>
        </select>
        <span class="field-hint">{$t('aiSettings.workflowModeHint')}</span>
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.workflowIdPrefix')}</span>
        <input type="text" bind:value={flow.execution.workflowIdPrefix} placeholder="ai-tool-run" />
      </label>
      <label class="template-prompt-field">
        <span>{$t('aiSettings.workflowName')}</span>
        <input type="text" bind:value={flow.execution.workflowName} placeholder="AI Tool Run" />
      </label>
    </div>
    <div class="template-prompt-actions">
      <button type="button" class="modal-secondary-button" on:click={onClose}>{$t('aiSettings.cancel')}</button>
      <button type="button" class="modal-primary-button" on:click={onSave}>{$t('aiSettings.save')}</button>
    </div>
  </div>
</div>

<style>
  .ai-test-row { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; }
  .ai-test-result { width: 100%; box-sizing: border-box; padding: 8px 10px; border-radius: 6px; border: 1px solid var(--border, #2a2f3a); font-size: 12px; line-height: 1.5; overflow-wrap: anywhere; user-select: text; }
  .ai-test-result.ok { border-color: #2f9e6b; }
  .ai-test-result.failed { border-color: #d0584f; }
  .ai-test-error { white-space: pre-wrap; }
  .ai-model-select { margin-top: 6px; width: 100%; }
</style>
