<script>
  import { onMount } from 'svelte';
  import { Button, Input, Badge } from '@chrissnell/chonky-ui';
  import {
    updateAprsOtaConfig,
    updateAprsOtaUploadCredentials,
    testAprsOtaUploadLogin,
    validateAprsOtaToken,
  } from '../../api/aprsota.js';
  import { api } from '../../lib/api.js';
  import { sendableBeacons } from '../../lib/messagesBeacon.js';
  import { MAX_APRS_TEXT } from '../../lib/aprsOtaHelpers.js';
  import { toasts } from '../../lib/stores.js';

  let {
    ourCall = '',
    config = {
      has_token: false,
      ota_user_id: '',
      api_base_url: 'https://aprsota.org',
      default_via: 'is_fallback',
      auto_beacon: true,
      beacon_id: 0,
    },
    onupdated,
    onsavemessages,
  } = $props();

  let tokenInput = $state('');
  let defaultVia = $state('is_fallback');
  let autoBeacon = $state(true);
  let beaconId = $state(0);
  let beacons = $state([]);
  let saving = $state(false);
  let testing = $state(false);
  let testResult = $state('');

  // Default messages are saved in the server config and sync between devices.
  // The limits leave room for the command word and a 9-character callsign.
  const CHASE_MAX = MAX_APRS_TEXT - 'CHASE '.length - 10;
  const QSL_MAX = MAX_APRS_TEXT - 'QSL '.length - 10;
  let chaseDefault = $state('');
  let qslDefault = $state('');
  let savingMessages = $state(false);

  // Refill a box only when its saved value changes (loaded, or synced from
  // another device), so the 10 s config reload does not overwrite typing.
  const savedChase = $derived(config.chase_message || '');
  const savedQsl = $derived(config.qsl_message || '');
  $effect(() => { chaseDefault = savedChase; });
  $effect(() => { qslDefault = savedQsl; });

  // Logbook upload credentials. The server stores them and never sends the key
  // or password back.
  let qrzKey = $state('');
  let eqslUser = $state('');
  let eqslPassword = $state('');
  let savingUploads = $state(false);
  let eqslUserLoaded = false;

  // The page re-reads the config every 10 s; fill the user name only once so
  // typing is not overwritten.
  $effect(() => {
    if (!eqslUserLoaded && config.eqsl_user) {
      eqslUser = config.eqsl_user;
      eqslUserLoaded = true;
    }
  });

  async function saveUploads(payload, message) {
    savingUploads = true;
    try {
      const next = await updateAprsOtaUploadCredentials(payload);
      qrzKey = '';
      eqslPassword = '';
      loginChecks = {};
      eqslUser = next?.eqsl_user ?? '';
      toasts.success(message);
      onupdated?.(next);
    } catch (e) {
      toasts.error(e?.message || 'Failed to save logbook login.');
    } finally {
      savingUploads = false;
    }
  }

  let testingLogin = $state(''); // service under test, or ''
  let loginChecks = $state({}); // service -> { ok, message }

  async function testLogin(service, payload) {
    testingLogin = service;
    loginChecks = { ...loginChecks, [service]: null };
    let check;
    try {
      check = await testAprsOtaUploadLogin(service, payload);
    } catch (e) {
      check = { ok: false, message: e?.message || 'The test failed.' };
    } finally {
      testingLogin = '';
    }
    loginChecks = { ...loginChecks, [service]: check };
    if (check?.ok) toasts.success(check.message);
    else toasts.error(check?.message || 'The test failed.');
  }

  async function saveDefaults() {
    savingMessages = true;
    const chase = chaseDefault.trim();
    const qsl = qslDefault.trim();
    if (await onsavemessages?.({ chase_message: chase, qsl_message: qsl })) {
      chaseDefault = chase;
      qslDefault = qsl;
      toasts.success('Default messages saved.');
    }
    savingMessages = false;
  }

  $effect(() => {
    defaultVia = config.default_via || 'is_fallback';
    autoBeacon = Boolean(config.auto_beacon);
    beaconId = Number(config.beacon_id || 0);
  });

  onMount(async () => {
    try {
      const rows = await api.get('/beacons');
      beacons = sendableBeacons(rows, ourCall);
    } catch {
      beacons = [];
    }
  });

  async function saveSettings() {
    saving = true;
    try {
      const payload = {
        default_via: defaultVia,
        auto_beacon: autoBeacon,
        beacon_id: Number(beaconId || 0),
      };
      if (tokenInput.trim()) {
        payload.api_token = tokenInput.trim();
      }
      const next = await updateAprsOtaConfig(payload);
      tokenInput = '';
      testResult = '';
      toasts.success('APRS OTA settings saved.');
      onupdated?.(next);
    } catch (e) {
      toasts.error(e?.message || 'Failed to save settings.');
    } finally {
      saving = false;
    }
  }

  async function clearToken() {
    saving = true;
    try {
      const next = await updateAprsOtaConfig({ clear_token: true });
      tokenInput = '';
      testResult = '';
      toasts.success('API token cleared.');
      onupdated?.(next);
    } catch (e) {
      toasts.error(e?.message || 'Failed to clear token.');
    } finally {
      saving = false;
    }
  }

  async function testToken() {
    testing = true;
    testResult = '';
    try {
      const info = await validateAprsOtaToken(tokenInput.trim());
      testResult = `Valid token · Client: ${info.name}`;
      toasts.success(testResult);
    } catch (e) {
      testResult = e?.message || 'Token validation failed.';
      toasts.error(testResult);
    } finally {
      testing = false;
    }
  }
</script>

<div class="settings-tab">
  <section class="card">
    <div class="card-hdr">
      <div>
        <h3>Optional HTTP API (aprsota.org)</h3>
        <p class="muted">
          Core APRS OTA works 100% over APRS messages without a token. The aprsota.org HTTP API
          needs an API token, which is free but not self-serve: email the aprsota.org operator as
          described in the
          <a href="https://aprsota.org/handbook/api" target="_blank" rel="noopener">API handbook</a>
          to get one. It unlocks live map-rich ops, upcoming plans, recent ops, and operator scoreboards.
          Keep the token private; it is stored on this Graywolf install only.
        </p>
      </div>
      <Badge variant={config.has_token ? 'success' : 'secondary'}>
        {config.has_token ? 'Token Configured' : 'RF-Only Mode'}
      </Badge>
    </div>

    <label class="field">
      <span class="label">Bearer Token</span>
      <Input
        type="password"
        bind:value={tokenInput}
        placeholder={config.has_token ? '•••••••••••••••• (configured — enter new token to replace)' : 'aprsota_...'}
      />
    </label>

    <div class="row-actions">
      <Button size="sm" onclick={testToken} disabled={testing || (!tokenInput.trim() && !config.has_token)}>
        {testing ? 'Testing…' : 'Test Token'}
      </Button>
      {#if config.has_token}
        <Button size="sm" onclick={clearToken} disabled={saving}>Clear Token</Button>
      {/if}
      {#if testResult}
        <span class="muted">{testResult}</span>
      {/if}
    </div>

    <div class="meta-kv muted">
      <span>Anonymous <code>OTA-User</code> ID:</span>
      <code>{config.ota_user_id || '—'}</code>
    </div>
    <p class="hint">A random ID sent with API requests. It holds no callsign or other personal data.</p>
  </section>

  <section class="card">
    <div>
      <h3>One-Click Messages</h3>
      <p class="muted">
        With a default saved, the <strong>Chase</strong> or <strong>QSL</strong> button transmits it
        right away. Leave a box blank to open the message window instead. Shared with your other devices when sync is on.
      </p>
    </div>

    <label class="field">
      <span class="label">Default Chase message ({chaseDefault.length}/{CHASE_MAX})</span>
      <Input bind:value={chaseDefault} maxlength={CHASE_MAX} placeholder="e.g. 599 from EM63" />
    </label>

    <label class="field">
      <span class="label">Default QSL message ({qslDefault.length}/{QSL_MAX})</span>
      <Input bind:value={qslDefault} maxlength={QSL_MAX} placeholder="e.g. 73 thanks!" />
    </label>

    <div class="row-actions">
      <Button variant="primary" onclick={saveDefaults} disabled={savingMessages}>Save Messages</Button>
    </div>
  </section>

  <section class="card">
    <div>
      <h3>Logbook Uploads</h3>
      <p class="muted">
        Adds <strong>Send to QRZ</strong> and <strong>Send to eQSL</strong> to the Logbook tab. These
        stay on this Graywolf install and are not synced to other devices.
      </p>
    </div>

    <label class="field">
      <span class="label">QRZ Logbook API key</span>
      <Input
        type="password"
        autocomplete="off"
        bind:value={qrzKey}
        placeholder={config.has_qrz_key ? 'Saved (enter a new key to replace)' : 'From your QRZ logbook settings'}
      />
      <span class="hint">QRZ requires an XML Logbook Data subscription or higher for uploads.</span>
    </label>
    <div class="row-actions">
      <Button
        size="sm"
        variant="primary"
        disabled={savingUploads || !qrzKey.trim()}
        onclick={() => saveUploads({ qrz_key: qrzKey.trim() }, 'QRZ key saved.')}
      >
        Save QRZ Key
      </Button>
      <Button
        size="sm"
        disabled={Boolean(testingLogin) || (!qrzKey.trim() && !config.has_qrz_key)}
        onclick={() => testLogin('qrz', { qrz_key: qrzKey.trim() })}
      >
        {testingLogin === 'qrz' ? 'Testing…' : 'Test'}
      </Button>
      {#if config.has_qrz_key}
        <Button size="sm" disabled={savingUploads} onclick={() => saveUploads({ clear_qrz: true }, 'QRZ key removed.')}>
          Remove
        </Button>
      {/if}
    </div>
    {#if loginChecks.qrz}
      <p class="check" class:bad={!loginChecks.qrz.ok} role="status">{loginChecks.qrz.message}</p>
    {/if}

    <label class="field">
      <span class="label">eQSL user name (callsign)</span>
      <Input autocomplete="off" bind:value={eqslUser} placeholder="Your eQSL.cc callsign" />
    </label>
    <label class="field">
      <span class="label">eQSL password</span>
      <Input
        type="password"
        autocomplete="new-password"
        bind:value={eqslPassword}
        placeholder={config.has_eqsl_password ? 'Saved (enter a new password to replace)' : ''}
      />
    </label>
    <div class="row-actions">
      <Button
        size="sm"
        variant="primary"
        disabled={savingUploads || !eqslUser.trim() || (!eqslPassword && !config.has_eqsl_password)}
        onclick={() => saveUploads({ eqsl_user: eqslUser.trim(), eqsl_password: eqslPassword }, 'eQSL login saved.')}
      >
        Save eQSL Login
      </Button>
      <Button
        size="sm"
        disabled={Boolean(testingLogin) || !eqslUser.trim() || (!eqslPassword && !config.has_eqsl_password)}
        onclick={() => testLogin('eqsl', { eqsl_user: eqslUser.trim(), eqsl_password: eqslPassword })}
      >
        {testingLogin === 'eqsl' ? 'Testing…' : 'Test'}
      </Button>
      {#if config.eqsl_user}
        <Button size="sm" disabled={savingUploads} onclick={() => saveUploads({ clear_eqsl: true }, 'eQSL login removed.')}>
          Remove
        </Button>
      {/if}
    </div>
    {#if loginChecks.eqsl}
      <p class="check" class:bad={!loginChecks.eqsl.ok} role="status">{loginChecks.eqsl.message}</p>
    {/if}
  </section>

  <section class="card">
    <h3>Operating Defaults</h3>

    <label class="field">
      <span class="label">Default Bot Command Transport</span>
      <select class="select" bind:value={defaultVia}>
        <option value="is_fallback">Auto (RF, APRS-IS fallback)</option>
        <option value="rf_only">RF only</option>
        <option value="is_only">APRS-IS only</option>
        <option value="both">Both RF &amp; APRS-IS</option>
      </select>
      <span class="hint">
        Note: <code>HOST</code> and <code>QSL</code> always transmit over RF regardless of this setting (aprsota.org rule #3).
      </span>
    </label>

    <label class="check-row">
      <input type="checkbox" bind:checked={autoBeacon} />
      <span>Automatically send confirming position beacon when the OTA bot prompts for one</span>
    </label>

    <label class="field">
      <span class="label">Confirming Beacon</span>
      <select class="select" bind:value={beaconId}>
        <option value={0}>Auto-select first enabled position beacon</option>
        {#each beacons as b}
          <option value={b.id}>{b.label}</option>
        {/each}
      </select>
    </label>

    <div class="row-actions">
      <Button variant="primary" onclick={saveSettings} disabled={saving}>
        {saving ? 'Saving…' : 'Save Settings'}
      </Button>
    </div>
  </section>
</div>

<style>
  .settings-tab { display: flex; flex-direction: column; gap: 16px; max-width: 720px; }
  .card {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .card-hdr { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
  .card h3 { margin: 0 0 4px; font-size: 15px; }
  .field { display: flex; flex-direction: column; gap: 4px; }
  .label { font-size: 12px; color: var(--text-secondary); }
  .select {
    background: var(--bg-tertiary);
    color: var(--text-primary);
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 8px 10px;
    font-size: 13px;
  }
  .check-row {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    cursor: pointer;
  }
  .check { margin: 0; font-size: 12px; color: var(--accent); }
  .check.bad { color: var(--error); }
  .row-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .meta-kv { display: flex; align-items: center; gap: 8px; font-size: 12px; flex-wrap: wrap; }
  .muted, .hint { font-size: 12px; color: var(--text-secondary); line-height: 1.4; }
</style>
