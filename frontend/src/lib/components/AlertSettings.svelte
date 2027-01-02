<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import { request, type AlertState } from '#lib/account.ts';
  export let alerts: AlertState;
  const changed = createEventDispatcher<{ changed: void }>();
  let webhook = '';
  let editing = false;
  let busy = false;
  let message = '';
  async function run(action: () => Promise<unknown>, done: string) {
    if (busy) return;
    busy = true; message = '';
    try { await action(); webhook = ''; editing = false; message = done; changed('changed'); }
    catch (error) { message = error instanceof Error ? error.message : 'Не вдалося зберегти.'; }
    finally { busy = false; }
  }
  const save = () => run(() => request('me/alerts', 'PUT', { webhook }), 'Готово. Тестове повідомлення вже у вашому каналі.');
  const remove = () => run(() => request('me/alerts', 'DELETE'), 'Сповіщення вимкнено.');
</script>
<section class="account-section"><h2>Сповіщення в Discord</h2>
  <article class="panel managed-server">
    <p class="muted">{alerts.enabled ? 'Увімкнено. Коли ваш сервер перестане відповідати або відновиться, у ваш канал прийде повідомлення.' : 'Отримуйте у свій канал повідомлення, коли ваш сервер перестає відповідати й коли відновлюється.'}</p>
    {#if alerts.rejected}<p class="notice" role="status">Discord більше не приймає збережений webhook, тому сповіщення вимкнено. Додайте новий.</p>{/if}
    {#if !alerts.enabled || editing}
      <form class="managed-form" on:submit|preventDefault={save}>
        <label class="application-field">Посилання на webhook *<input bind:value={webhook} type="url" required maxlength="300" autocomplete="off" spellcheck="false" placeholder="https://discord.com/api/webhooks/…" /><small>У Discord: налаштування каналу → Інтеграції → Вебхуки → створити й скопіювати URL. Нікому його не показуйте.</small></label>
        <div class="managed-actions"><button class="button button-primary" type="submit" disabled={busy}>{busy?'Перевірка…':'Увімкнути'}</button>{#if editing}<button class="button" type="button" disabled={busy} on:click={() => {editing=false;message='';}}>Скасувати</button>{/if}</div>
      </form>
    {:else}
      <div class="managed-actions"><button class="button" disabled={busy} on:click={() => {editing=true;message='';}}>Змінити канал</button><button class="button" disabled={busy} on:click={remove}>Вимкнути</button></div>
    {/if}
    {#if message}<p class="application-message" role="status">{message}</p>{/if}
  </article>
</section>
