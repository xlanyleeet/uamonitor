<script lang="ts">
  import { me } from '#lib/account.ts';
  export let next = '/account';
  export let title = 'Увійдіть, щоб продовжити';
  export let text = 'Ми отримаємо лише ваш Discord ID та ім’я. Доступу до повідомлень, серверів чи пошти моніторинг не має.';
</script>
<section class="panel login-panel">
  {#if $me && !$me.enabled}<h2>Вхід ще не підключено</h2><p class="muted">Адміністрація моніторингу ще не налаштувала вхід через Discord.</p>
  {:else}<h2>{title}</h2><p class="muted">{text}</p><a class="button button-primary" href={'/api/auth/discord?next='+next} data-sveltekit-reload>Увійти через Discord</a>{/if}
</section>
