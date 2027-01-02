<script lang="ts">
  import { onMount, tick } from 'svelte';
  import LoginPanel from '#lib/components/LoginPanel.svelte';
  import ServerEditor from '#lib/components/ServerEditor.svelte';
  import { applicationLabel, loadMe, me, request, type ManagedServer } from '#lib/account.ts';
  import { httpURL, timeLabel } from '#lib/presentation.ts';
  interface AdminApplication { id: string; payload: Record<string, string>; status: string; reason: string; serverID: number | null; createdAt: string; decidedAt: string | null; applicant: string; decidedBy: string; competing: number; }
  let applications: AdminApplication[] = [];
  let servers: ManagedServer[] = [];
  interface Admin { id: string; username: string; name: string; main: boolean; addedBy: string; }
  let admins: Admin[] = [];
  let newAdmin = '';
  let adminMessage = '';
  let confirmRemove = '';
  let tab: 'applications' | 'servers' | 'admins' = 'applications';
  let loaded = false;
  let busy = '';
  let message = '';
  let query = '';
  let reasons: Record<string, string> = {};
  let errors: Record<string, string> = {};
  const access: Record<string, string> = { open: 'Відкритий вхід', whitelist: 'Whitelist або заявка', paid: 'Платний доступ', other: 'Інші умови' };
  const fields = (p: Record<string, string>): [string, string][] => ([
    ['Опис', p.description], ['Версії та режими', p.versions+' · '+p.modes], ['Сайт', p.website], ['Спільнота', p.community], ['Правила', p.rules],
    ['Мова', p.language], ['Вхід', access[p.access]+(p.accessDetails ? '. '+p.accessDetails : '')],
    ['Представник', p.owner ? p.owner+(p.role==='owner'?' · власник':' · адміністрація') : ''], ['Контакт', p.contact ? p.channel+': '+p.contact : ''], ['Коментар', p.note]
  ] as [string, string][]).filter(([, value]) => value);
  async function load() {
    try {
      const [a, s, d] = await Promise.all([request<{ applications: AdminApplication[] }>('admin/applications'), request<{ servers: ManagedServer[] }>('admin/servers'), request<{ admins: Admin[] }>('admin/admins')]);
      applications = a.applications; servers = s.servers; admins = d.admins; loaded = true; message = '';
    } catch (error) { message = error instanceof Error ? error.message : ''; }
  }
  async function decide(id: string, decision: 'approve' | 'reject') {
    const reason = (reasons[id] || '').trim();
    if (decision === 'reject' && reason.length < 5) { errors = { ...errors, [id]: 'Напишіть причину відмови, її побачить власник.' }; return; }
    busy = id; errors = { ...errors, [id]: '' };
    try { await request('admin/applications/' + id, 'POST', { decision, reason }); await load(); }
    catch (error) { errors = { ...errors, [id]: error instanceof Error ? error.message : '' }; }
    finally { busy = ''; }
  }
  async function changeAdmin(id: string, method: 'PUT' | 'DELETE') {
    if (busy) return;
    busy = id; adminMessage = '';
    try { await request('admin/admins/' + encodeURIComponent(id), method); if (method === 'PUT') newAdmin = ''; adminMessage = method === 'PUT' ? 'Адміністратора додано.' : 'Адміністратора прибрано.'; await load(); }
    catch (error) { adminMessage = error instanceof Error ? error.message : ''; }
    finally { busy = ''; confirmRemove = ''; }
  }
  onMount(async () => {
    await loadMe();
    if (!$me) { message = 'Немає зв’язку із сервером. Оновіть сторінку.'; return; }
    if (!$me.user?.admin) return;
    await load();
    await tick();
    // The Discord message links straight to its application.
    if (/^#[a-f0-9]{24}$/.test(location.hash)) document.getElementById(location.hash.slice(1))?.scrollIntoView();
  });
  $: pending = applications.filter(a => a.status === 'pending');
  $: decided = applications.filter(a => a.status !== 'pending');
  $: q = query.trim().toLocaleLowerCase('uk-UA');
  $: shown = servers.filter(s => !q || [s.name, s.ip, s.ownerName, s.ownerID].some(v => v.toLocaleLowerCase('uk-UA').includes(q)));
</script>
<svelte:head><title>Адмінка — UAMonitor</title><meta name="robots" content="noindex" /></svelte:head>
<section class="account-heading"><div><p class="eyebrow">АДМІНІСТРУВАННЯ</p><h1>Адмінка</h1></div></section>
{#if message}<p class="notice" role="status">{message}</p>{/if}
{#if $me && !$me.user}<LoginPanel next="/admin" />
{:else if $me?.user && !$me.user.admin}<section class="panel login-panel"><h2>Немає доступу</h2><p class="muted">Цей розділ лише для адміністраторів моніторингу. Ваш Discord ID: <code>{$me.user.id}</code></p><a class="button" href="/account">До моїх серверів</a></section>
{:else if loaded}
  <div class="admin-tabs"><button class="button" class:button-primary={tab==='applications'} aria-pressed={tab==='applications'} on:click={() => tab='applications'}>Заявки · {pending.length}</button><button class="button" class:button-primary={tab==='servers'} aria-pressed={tab==='servers'} on:click={() => tab='servers'}>Сервери · {servers.length}</button><button class="button" class:button-primary={tab==='admins'} aria-pressed={tab==='admins'} on:click={() => tab='admins'}>Адміни · {admins.length}</button></div>
  {#if tab==='applications'}
    <section class="account-section" aria-label="Нові заявки">
      {#each pending as a (a.id)}<article class="panel admin-application" id={a.id}>
        <div class="account-application"><div><h3>{a.payload.name}</h3><p class="small muted">{a.payload.host}:{a.payload.port} · {timeLabel(a.createdAt,true)}{a.applicant ? ' · '+a.applicant : ''}</p></div></div>
        {#if a.competing}<p class="application-message"><strong>На цю адресу є ще заявок: {a.competing}.</strong> Перевірте, хто справді представляє сервер. Після схвалення решту буде відхилено.</p>{/if}
        <dl class="application-review">{#each fields(a.payload) as [label, value]}<div><dt>{label}</dt><dd>{#if httpURL(value)}<a class="text-link" href={httpURL(value)} target="_blank" rel="noopener noreferrer">{value}</a>{:else}{value}{/if}</dd></div>{/each}</dl>
        <label class="application-field">Причина відмови або примітка<textarea bind:value={reasons[a.id]} maxlength="1000" rows="2" placeholder="Обов’язкова для відмови. Власник побачить цей текст."></textarea></label>
        {#if errors[a.id]}<p class="application-message" role="status">{errors[a.id]}</p>{/if}
        <div class="managed-actions"><button class="button button-primary" disabled={!!busy} on:click={() => decide(a.id,'approve')}>{busy===a.id?'Збереження…':'Схвалити'}</button><button class="button button-danger" disabled={!!busy} on:click={() => decide(a.id,'reject')}>Відхилити</button></div>
      </article>{:else}<p class="muted">Нових заявок немає.</p>{/each}
    </section>
    {#if decided.length}<section class="account-section"><h2>Останні рішення</h2>{#each decided as a (a.id)}<article class="panel account-application"><div><h3>{a.payload.name}</h3><p class="small muted">{a.payload.host}:{a.payload.port}{a.decidedAt ? ' · '+timeLabel(a.decidedAt,true) : ''}{a.decidedBy ? ' · вирішив(-ла) '+a.decidedBy : ''}</p></div><span class="tag">{applicationLabel[a.status] || a.status}</span>{#if a.reason}<p class="application-decision-reason">{a.reason}</p>{/if}</article>{/each}</section>{/if}
  {:else if tab==='admins'}
    <section class="account-section" aria-label="Адміністратори">
      {#if $me?.user?.mainAdmin}<form class="panel admin-add" on:submit|preventDefault={() => changeAdmin(newAdmin.trim(),'PUT')}>
        <label class="application-field">Discord ID нового адміністратора<input bind:value={newAdmin} required inputmode="numeric" pattern="\s*[0-9]+\s*" maxlength="24" placeholder="Лише цифри" /><small>Людина побачить свій ID на сайті: увійти й відкрити «Кабінет». Права діють одразу.</small></label>
        <button class="button button-primary" type="submit" disabled={!!busy}>Додати адміністратора</button>
      </form>{:else}<p class="small muted">Змінювати список можуть лише головні адміністратори.</p>{/if}
      {#if adminMessage}<p class="application-message" role="status">{adminMessage}</p>{/if}
      {#each admins as a (a.id)}<article class="panel account-application"><div><h3>{a.name || 'Ще не входив(-ла)'}</h3><p class="small muted">{a.username ? '@'+a.username+' · ' : ''}{a.id}{a.addedBy && !a.main ? ' · додано: '+a.addedBy : ''}</p></div>
        {#if a.main}<span class="tag">Головний</span>{:else if $me?.user?.mainAdmin}<div class="managed-actions">{#if confirmRemove===a.id}<button class="button button-danger" disabled={!!busy} on:click={() => changeAdmin(a.id,'DELETE')}>Так, прибрати</button><button class="button" on:click={() => confirmRemove=''}>Ні</button>{:else}<button class="button button-danger" disabled={!!busy} on:click={() => confirmRemove=a.id}>Прибрати</button>{/if}</div>{/if}</article>{/each}
    </section>
  {:else}
    <section class="account-section" aria-label="Усі сервери">
      <label class="application-field">Пошук<input type="search" bind:value={query} placeholder="Назва, адреса або власник" /></label>
      {#each shown as server (server.id)}<ServerEditor {server} admin on:changed={load} />{:else}<p class="muted">Серверів не знайдено.</p>{/each}
    </section>
  {/if}
{:else if !message}<p class="muted" role="status">Завантаження…</p>{/if}
