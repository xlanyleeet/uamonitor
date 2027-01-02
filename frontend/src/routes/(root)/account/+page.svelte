<script lang="ts">
  import { onMount } from 'svelte';
  import AlertSettings from '#lib/components/AlertSettings.svelte';
  import Icon from '#lib/components/Icon.svelte';
  import LoginPanel from '#lib/components/LoginPanel.svelte';
  import ServerEditor from '#lib/components/ServerEditor.svelte';
  import { applicationLabel, loadMe, me, request, type AlertState, type ManagedServer } from '#lib/account.ts';
  import { timeLabel } from '#lib/presentation.ts';
  interface OwnApplication { id: string; name: string; host: string; port: number; status: string; reason: string; serverID: number | null; createdAt: string; }
  let servers: ManagedServer[] = [];
  let applications: OwnApplication[] = [];
  let alerts: AlertState = { enabled: false, rejected: false };
  let loaded = false;
  let message = '';
  let notice = '';
  const loginProblems: Record<string, string> = {
    cancelled: 'Вхід скасовано.', expired: 'Спроба входу застаріла. Спробуйте ще раз.', failed: 'Discord не підтвердив вхід. Спробуйте ще раз за хвилину.'
  };
  async function load() {
    message = '';
    try { ({ servers, applications, alerts } = await request<{ servers: ManagedServer[]; applications: OwnApplication[]; alerts: AlertState }>('me/servers')); loaded = true; }
    catch (error) { message = error instanceof Error ? error.message : ''; }
  }
  async function logout() {
    try { await request('auth/logout', 'POST'); location.assign('/'); }
    catch (error) { message = error instanceof Error ? error.message : ''; }
  }
  onMount(async () => {
    notice = loginProblems[new URLSearchParams(location.search).get('login') || ''] || '';
    await loadMe();
    if ($me?.user) await load();
    else if (!$me) message = 'Немає зв’язку із сервером. Оновіть сторінку.';
  });
  // An approved application is already shown as a server.
  $: open = applications.filter(a => a.status !== 'approved' || !servers.some(s => s.id === a.serverID));
</script>
<svelte:head><title>Мої сервери — UAMonitor</title><meta name="robots" content="noindex" /></svelte:head>
<section class="account-heading"><div><p class="eyebrow">ОСОБИСТИЙ КАБІНЕТ</p><h1>Мої сервери</h1>{#if $me?.user}<p class="muted">Ви ввійшли як {$me.user.name} <span class="small">@{$me.user.username} · ID {$me.user.id}</span></p>{/if}</div>
  {#if $me?.user}<div class="managed-actions">{#if $me.user.admin}<a class="button" href="/admin">Адмінка</a>{/if}<button class="button" on:click={logout}>Вийти</button></div>{/if}</section>
{#if notice}<p class="notice" role="status">{notice}</p>{/if}
{#if message}<p class="notice" role="status">{message}</p>{/if}
{#if $me && !$me.user}<LoginPanel title="Керуйте своїми серверами" />
{:else if loaded}
  <section class="account-section" aria-label="Сервери">
    {#each servers as server (server.id)}<ServerEditor {server} on:changed={load} />{:else}<div class="panel login-panel"><h2>Серверів поки немає</h2><p class="muted">Подайте заявку, і після схвалення сервер з’явиться тут. Якщо ваш сервер уже є в каталозі, попросіть адміністрацію закріпити його за вашим Discord ID: <code>{$me?.user?.id}</code>.</p></div>{/each}
    <a class="button button-primary account-add" href="/add-server"><Icon name="plus" size={16} />Додати сервер</a>
  </section>
  {#if servers.length || alerts.enabled}<AlertSettings {alerts} on:changed={load} />{/if}
  {#if open.length}<section class="account-section"><h2>Заявки</h2>
    {#each open as application (application.id)}<article class="panel account-application"><div><h3>{application.name}</h3><p class="small muted">{application.host}:{application.port} · подано {timeLabel(application.createdAt,true)}</p></div><span class="tag">{applicationLabel[application.status] || application.status}</span>
      {#if application.reason}<p class="application-decision-reason">{application.reason}</p>{/if}</article>{/each}
  </section>{/if}
{:else if !message}<p class="muted" role="status">Завантаження…</p>{/if}
