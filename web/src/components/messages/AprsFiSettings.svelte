<script>
  import { onMount } from 'svelte';
  import { Toggle, Box, Input, Button } from '@chrissnell/chonky-ui';
  import { getAprsFiConfig, putAprsFiConfig, testAprsFi } from '../../api/messages.js';
  import { toasts } from '../../lib/stores.js';

  let enabled = $state(false);
  let apiKey = $state('');
  let hasKey = $state(false);
  let extraCalls = $state('');
  let lastFetchAt = $state('');
  let lastError = $state('');
  let saving = $state(false);
  let testing = $state(false);

  function apply(cfg) {
    enabled = !!cfg?.enabled;
    hasKey = !!cfg?.has_api_key;
    extraCalls = cfg?.extra_calls || '';
    lastFetchAt = cfg?.last_fetch_at || '';
    lastError = cfg?.last_error || '';
  }

  onMount(async () => {
    const cfg = await getAprsFiConfig().catch(() => null);
    if (cfg) apply(cfg);
  });

  async function save(extra = {}) {
    if (saving) return;
    saving = true;
    try {
      apply(await putAprsFiConfig({
        enabled,
        api_key: apiKey.trim(),
        extra_calls: extraCalls,
        ...extra,
      }));
      apiKey = '';
      toasts.success('aprs.fi settings saved');
    } catch (e) {
      toasts.error(e?.message || 'Could not save aprs.fi settings');
    } finally {
      saving = false;
    }
  }

  function removeKey() {
    enabled = false;
    save({ enabled: false, api_key: '', clear_api_key: true });
  }

  async function test() {
    if (testing) return;
    testing = true;
    try {
      const res = await testAprsFi(apiKey.trim());
      toasts.success(`API key works. aprs.fi returned ${res?.found ?? 0} recent message(s).`);
    } catch (e) {
      toasts.error(e?.message || 'aprs.fi test failed');
    } finally {
      testing = false;
    }
  }
</script>

<Box title="aprs.fi backfill">
  <p class="hint">
    Pull in direct messages you missed while graywolf was off, and ones you
    sent from another radio or app. Data comes from
    <a href="https://aprs.fi/" target="_blank" rel="noopener noreferrer">aprs.fi</a>
    using your own API key, found on your
    <a href="https://aprs.fi/account/" target="_blank" rel="noopener noreferrer">aprs.fi account page</a>.
  </p>
  <p class="hint">
    Graywolf only asks aprs.fi while you are viewing messages. aprs.fi
    returns at most the 10 latest messages per request, so long gaps may not
    be filled completely. Backfilled messages are never acknowledged or
    transmitted.
  </p>

  <form class="fields" onsubmit={(e) => { e.preventDefault(); save(); }}>
    <Toggle checked={enabled} onCheckedChange={(v) => (enabled = v)} label="Enable backfill" />
    <label for="aprsfi-key">API key</label>
    <Input
      id="aprsfi-key"
      type="password"
      autocomplete="off"
      bind:value={apiKey}
      placeholder={hasKey ? 'Saved. Enter a new key to replace it.' : 'Enter your aprs.fi API key'}
    />
    <label for="aprsfi-calls">Other call signs to check (optional)</label>
    <Input
      id="aprsfi-calls"
      type="text"
      bind:value={extraCalls}
      placeholder="N0CALL-7, N0CALL-9"
    />
    <p class="hint">Your station call sign and bare call sign are always checked.</p>
    <div class="actions">
      <Button variant="primary" type="submit" disabled={saving}>Save</Button>
      <Button type="button" onclick={test} disabled={testing || (!hasKey && !apiKey.trim())}>
        {testing ? 'Testing…' : 'Test'}
      </Button>
      {#if hasKey}
        <Button variant="ghost" type="button" onclick={removeKey}>Remove key</Button>
      {/if}
    </div>
  </form>

  {#if lastError}
    <p class="err" role="alert">Last fetch failed: {lastError}</p>
  {:else if lastFetchAt}
    <p class="hint">Last checked {new Date(lastFetchAt).toLocaleString()}</p>
  {/if}
</Box>

<style>
  .hint {
    margin-top: 0;
    font-size: 13px;
    color: var(--text-muted);
  }
  .hint a {
    color: var(--color-primary, #4a9eff);
    text-decoration: underline;
  }
  .fields {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 420px;
  }
  .fields label {
    font-size: 13px;
    font-weight: 500;
  }
  .actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .err {
    font-size: 13px;
    color: var(--color-danger, #e5484d);
  }
</style>
