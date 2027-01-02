<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import { request, type ManagedServer } from '#lib/account.ts';
  import { address, timeLabel } from '#lib/presentation.ts';
  import StatusBadge from './StatusBadge.svelte';
  import Icon from './Icon.svelte';
  export let server: ManagedServer;
  export let admin = false;
  const changed = createEventDispatcher<{ changed: void }>();
  let editing = false;
  let busy = false;
  let confirmDelete = false;
  let message = '';
  let draft = { ...server };
  function edit() { draft = { ...server }; message = ''; confirmDelete = false; editing = true; }
  const payload = (s: ManagedServer) => {
    const { name, description, link, telegram, discord, youtube, ip, port, hidden, ownerID } = s;
    const profile = { name, description, link, telegram, discord, youtube };
    return admin ? { ...profile, ip, port, hidden, ownerID: ownerID.trim() } : profile;
  };
  async function run(action: () => Promise<unknown>, done: string) {
    if (busy) return;
    busy = true; message = '';
    try { await action(); message = done; editing = false; confirmDelete = false; changed('changed'); }
    catch (error) { message = error instanceof Error ? error.message : 'Не вдалося зберегти.'; }
    finally { busy = false; }
  }
  const path = () => (admin ? 'admin' : 'me') + '/servers/' + server.id;
  const save = () => run(() => request(path(), 'PUT', payload(draft)), 'Зміни збережено. У каталозі вони з’являться протягом хвилини.');
  const toggle = () => run(() => request(path(), 'PUT', payload({ ...server, hidden: !server.hidden })), server.hidden ? 'Сервер знову в каталозі.' : 'Сервер приховано.');
  const remove = () => run(() => request(path(), 'DELETE'), 'Сервер видалено.');
</script>
<article class="panel managed-server">
  <div class="managed-heading">
    <img src={server.hasIcon ? '/icons/'+server.id : '/favicon.png'} alt="" width="48" height="48" />
    <div class="managed-identity"><h3>{server.name}</h3><p class="small muted">{address(server)}</p>
      <p class="managed-state">{#if server.hidden}<span class="tag">Приховано</span>{:else}<StatusBadge status={server.status ?? undefined} />{/if}
        {#if server.status && !server.hidden}<span class="small muted">{server.status.isOnline ? 'Гравців: '+(server.status.onlineCount ?? 0)+' · ' : ''}{timeLabel(server.status.date,true)}</span>{/if}</p>
      {#if admin}<p class="small muted">Власник: {server.ownerID ? (server.ownerName || 'ще не входив')+' · '+server.ownerID : 'не призначено'}</p>{/if}
    </div>
  </div>
  {#if server.hidden && !admin}<p class="small muted">Адміністрація прибрала сервер із каталогу. Він не перевіряється, доки його не повернуть.</p>{/if}
  {#if editing}
    <form class="managed-form" on:submit|preventDefault={save}>
      <label class="application-field">Назва *<input bind:value={draft.name} required minlength="2" maxlength="100" /></label>
      {#if admin}<div class="application-field-row address-fields"><label class="application-field">Адреса *<input bind:value={draft.ip} required maxlength="253" spellcheck="false" /></label><label class="application-field">Порт *<input bind:value={draft.port} required inputmode="numeric" pattern="[0-9]+" maxlength="5" /></label></div>{/if}
      <label class="application-field">Опис<textarea bind:value={draft.description} maxlength="5000" rows="6"></textarea><small>Підтримується Markdown. {draft.description.length}/5000</small></label>
      <div class="application-field-row"><label class="application-field">Вебсайт<input bind:value={draft.link} type="url" maxlength="500" placeholder="https://…" /></label><label class="application-field">YouTube<input bind:value={draft.youtube} type="url" maxlength="500" placeholder="https://www.youtube.com/@…" /></label></div>
      <div class="application-field-row"><label class="application-field">Discord<input bind:value={draft.discord} maxlength="200" placeholder="https://discord.gg/…" /></label><label class="application-field">Telegram<input bind:value={draft.telegram} maxlength="200" placeholder="@назва" /></label></div>
      {#if admin}<label class="application-field">Discord ID власника<input bind:value={draft.ownerID} inputmode="numeric" pattern="[0-9]*" maxlength="20" placeholder="Лише цифри" /><small>Discord → Налаштування → Розширені → Режим розробника, потім «Копіювати ID» у профілі людини.</small></label>
      {:else}<p class="small muted">Щоб змінити адресу або порт, зверніться до адміністрації моніторингу.</p>{/if}
      <div class="managed-actions"><button class="button button-primary" type="submit" disabled={busy}>{busy?'Збереження…':'Зберегти'}</button><button class="button" type="button" disabled={busy} on:click={() => {editing=false;message='';}}>Скасувати</button></div>
    </form>
  {:else}
    <div class="managed-actions"><button class="button" disabled={busy} on:click={edit}>Редагувати</button>
      {#if !server.hidden}<a class="button" href={'/server/'+server.id}>Сторінка сервера<Icon name="chevron" size={15} /></a>{/if}
      {#if admin}<button class="button" disabled={busy} on:click={toggle}>{server.hidden?'Повернути в каталог':'Приховати'}</button>
        {#if server.hidden}{#if confirmDelete}<button class="button button-danger" disabled={busy} on:click={remove}>Так, видалити з історією</button><button class="button" disabled={busy} on:click={() => confirmDelete=false}>Ні</button>{:else}<button class="button button-danger" disabled={busy} on:click={() => confirmDelete=true}>Видалити назавжди</button>{/if}{/if}{/if}
    </div>
  {/if}
  {#if message}<p class="application-message" role="status">{message}</p>{/if}
</article>
